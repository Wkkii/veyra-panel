package service

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zayvian/veyra-panel/internal/store"
)

func TestWebhookOffByDefaultAndTestSends(t *testing.T) {
	svc := newTestService(t)
	if u, err := svc.WebhookURL(); err != nil || u != "" {
		t.Fatalf("default webhook = %q, %v; want off", u, err)
	}
	if err := svc.TestWebhook(); err == nil {
		t.Fatal("test with no URL should fail")
	}
	if err := svc.SetWebhookURL("ftp://example.com/hook"); err == nil {
		t.Fatal("non-http webhook should be rejected")
	}

	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.Store(body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	if err := svc.SetWebhookURL(srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := svc.TestWebhook(); err != nil {
		t.Fatalf("test webhook: %v", err)
	}
	var payload map[string]string
	if err := json.Unmarshal(got.Load().([]byte), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["event"] != "test" || payload["message"] == "" || payload["time"] == "" {
		t.Fatalf("payload = %v", payload)
	}
}

func TestNotifySuppressesRepeats(t *testing.T) {
	svc := newTestService(t)
	var count atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if err := svc.SetWebhookURL(srv.URL); err != nil {
		t.Fatal(err)
	}
	svc.Notify("node_offline", "HK", "down")
	svc.Notify("node_offline", "HK", "down again") // suppressed
	svc.Notify("node_offline", "JP", "down")       // different key: sent
	deadline := time.Now().Add(3 * time.Second)
	for count.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := count.Load(); got != 2 {
		t.Fatalf("webhook deliveries = %d, want 2", got)
	}
}

func TestLoginLockoutPersistsAndClears(t *testing.T) {
	svc := newTestService(t)
	now := time.Now()
	for i := 1; i <= LoginLockoutThreshold; i++ {
		locked, err := svc.RecordLoginFailure("1.2.3.4", "admin", now)
		if err != nil {
			t.Fatal(err)
		}
		if want := i == LoginLockoutThreshold; locked != want {
			t.Fatalf("failure %d locked=%v want %v", i, locked, want)
		}
	}
	until, err := svc.LoginLockedUntil("1.2.3.4", "admin", now)
	if err != nil || until.IsZero() {
		t.Fatalf("locked until = %v, %v", until, err)
	}
	// A different address for the same username is not locked.
	if until, _ := svc.LoginLockedUntil("5.6.7.8", "admin", now); !until.IsZero() {
		t.Fatal("other IP should not be locked")
	}
	// After the lock expires the count restarts: one failure is not a lock.
	later := now.Add(LoginLockoutFor + time.Minute)
	if until, _ := svc.LoginLockedUntil("1.2.3.4", "admin", later); !until.IsZero() {
		t.Fatal("lock should have expired")
	}
	if locked, _ := svc.RecordLoginFailure("1.2.3.4", "admin", later); locked {
		t.Fatal("first failure after expiry must not lock")
	}
	// Success clears.
	if err := svc.ClearLoginFailures("1.2.3.4", "admin"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < LoginLockoutThreshold-1; i++ {
		if locked, _ := svc.RecordLoginFailure("1.2.3.4", "admin", later); locked {
			t.Fatal("locked before threshold after clear")
		}
	}
}

// fakeSOCKS5 is a minimal no-auth SOCKS5 server that dials the requested
// target, enough to exercise the probe's handshake.
func fakeSOCKS5(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 512)
				n, err := c.Read(buf) // greeting
				if err != nil || n < 2 {
					return
				}
				c.Write([]byte{0x05, 0x00})
				n, err = c.Read(buf) // request
				if err != nil || n < 4 {
					return
				}
				var target string
				switch buf[3] {
				case 0x01:
					target = net.JoinHostPort(net.IP(buf[4:8]).String(),
						strconv.Itoa(int(buf[8])<<8|int(buf[9])))
				case 0x03:
					l := int(buf[4])
					target = net.JoinHostPort(string(buf[5:5+l]),
						strconv.Itoa(int(buf[5+l])<<8|int(buf[6+l])))
				default:
					return
				}
				up, err := net.DialTimeout("tcp", target, 5*time.Second)
				if err != nil {
					c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				go io.Copy(up, c)
				io.Copy(c, up)
			}(c)
		}
	}()
	h, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ = strconv.Atoi(p)
	return h, port
}

func TestProbeExitThroughSOCKS5AndHTTP(t *testing.T) {
	// Local target standing in for the probe page; probeExit always fetches
	// the real target, so exercise dialSOCKS5 directly plus the HTTP proxy
	// path against a local origin via a swapped target is not possible —
	// instead verify the SOCKS5 dial reaches a local server end to end.
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer origin.Close()
	ou, _ := url.Parse(origin.URL)

	host, port := fakeSOCKS5(t)
	conn, err := dialSOCKS5(context.Background(),
		net.JoinHostPort(host, strconv.Itoa(port)), ou.Host, "", "")
	if err != nil {
		t.Fatalf("dialSOCKS5: %v", err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.0\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(conn)
	if err != nil || len(body) == 0 {
		t.Fatalf("read through socks5: %v %q", err, body)
	}

	// A dead proxy must fail fast, not hang the probe loop.
	dead := Exit{Kind: ExitSOCKS, Server: "127.0.0.1", Port: 1}
	start := time.Now()
	if err := probeExit(context.Background(), dead); err == nil {
		t.Fatal("probe through dead socks5 should fail")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("probe through dead socks5 took too long")
	}
	deadHTTP := Exit{Kind: ExitHTTP, Server: "127.0.0.1", Port: 1}
	if err := probeExit(context.Background(), deadHTTP); err == nil {
		t.Fatal("probe through dead http proxy should fail")
	}
}

func TestProbeSkipReasons(t *testing.T) {
	for _, kind := range []string{ExitWarp, ExitImport, ExitNode, ExitDNS} {
		if probeSkipReason(kind) == "" {
			t.Errorf("%s should be skipped with a reason", kind)
		}
	}
	for _, kind := range []string{ExitSOCKS, ExitHTTP} {
		if probeSkipReason(kind) != "" {
			t.Errorf("%s should be probed", kind)
		}
	}
}

func TestBackupTempProducesReadableDB(t *testing.T) {
	svc := newTestService(t)
	if err := svc.SetWebhookURL("https://example.com/hook"); err != nil {
		t.Fatal(err)
	}
	path, err := svc.Store().BackupTemp()
	if err != nil {
		t.Fatal(err)
	}
	// The snapshot opens as a store and carries the settings.
	st2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if v, _ := st2.Setting(settingWebhookURL); v != "https://example.com/hook" {
		t.Fatalf("backup setting = %q", v)
	}
}
