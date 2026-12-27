package service

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Exit health probing, from the panel side. Only SOCKS5 and HTTP exits can
// be dialled from here: they are plain proxies with an address. WARP and
// imported exits exist only inside a node's sing-box, node exits are the
// nodes themselves (their online state is already reported), and DNS exits
// are resolvers — those are skipped with the reason recorded, not probed
// badly.
//
// The probe fetches a tiny stable HTTPS page through the exit. Three
// consecutive failures declare the exit down (one failure is weather);
// the first success after that declares it recovered. Both transitions go
// to the webhook; steady state stays quiet.

const (
	exitProbeTarget   = "https://www.cloudflare.com/cdn-cgi/trace"
	exitProbeInterval = 5 * time.Minute
	exitProbeFailures = 3 // consecutive failures before "down"
)

// ExitProbeInfo is one exit's probe state for display.
type ExitProbeInfo struct {
	Down     bool
	Failures int
	LastOK   time.Time
	LastErr  string
	Skipped  string // non-empty: not probed from the panel, and why
}

type exitProbeState struct {
	mu    sync.Mutex
	byID  map[int64]*ExitProbeInfo
	quota map[string]bool // user name -> already notified at >=80%
}

func (s *Service) probeLedger() *exitProbeState {
	s.probeOnce.Do(func() {
		s.probeSt = &exitProbeState{byID: map[int64]*ExitProbeInfo{}, quota: map[string]bool{}}
	})
	return s.probeSt
}

// ExitProbeStatus returns a copy of the current probe state by exit id.
func (s *Service) ExitProbeStatus() map[int64]ExitProbeInfo {
	st := s.probeLedger()
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make(map[int64]ExitProbeInfo, len(st.byID))
	for id, info := range st.byID {
		out[id] = *info
	}
	return out
}

// StartExitProbeLoop probes every exitProbeInterval until ctx ends, with a
// first round shortly after start so the state is not blank for five
// minutes. The traffic-quota check rides the same loop.
func (s *Service) StartExitProbeLoop(ctx context.Context) {
	go func() {
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			s.ProbeExitsOnce(ctx)
			s.checkTrafficQuotas()
			timer.Reset(exitProbeInterval)
		}
	}()
}

// ProbeExitsOnce runs one probe round over every configured exit.
func (s *Service) ProbeExitsOnce(ctx context.Context) {
	unlock, err := s.Unlock()
	if err != nil {
		if s.log != nil {
			s.log.Warn("exit probe: read exits", "error", err)
		}
		return
	}
	st := s.probeLedger()
	seen := map[int64]bool{}
	for _, e := range unlock.Exits {
		seen[e.ID] = true
		reason := probeSkipReason(e.Kind)
		if e.ProbeOff {
			reason = "已在出口编辑里关闭面板探测"
		}
		if reason != "" {
			st.mu.Lock()
			info := st.byID[e.ID]
			if info == nil {
				info = &ExitProbeInfo{}
				st.byID[e.ID] = info
			}
			info.Skipped = reason
			st.mu.Unlock()
			continue
		}
		err := probeExit(ctx, e)
		st.mu.Lock()
		info := st.byID[e.ID]
		if info == nil {
			info = &ExitProbeInfo{}
			st.byID[e.ID] = info
		}
		info.Skipped = ""
		wasDown := info.Down
		if err == nil {
			info.Failures = 0
			info.LastOK = time.Now()
			info.LastErr = ""
			info.Down = false
		} else {
			info.Failures++
			info.LastErr = err.Error()
			if info.Failures >= exitProbeFailures {
				info.Down = true
			}
		}
		nowDown, fails := info.Down, info.Failures
		st.mu.Unlock()

		switch {
		case nowDown && !wasDown:
			if s.log != nil {
				s.log.Warn("unlock exit probe failing", "exit", e.Name, "failures", fails, "error", err)
			}
			s.Notify("exit_down", e.Name,
				fmt.Sprintf("解锁出口「%s」连续 %d 次探测失败，可能已不可用：%v", e.Name, fails, err))
		case wasDown && err == nil:
			if s.log != nil {
				s.log.Info("unlock exit probe recovered", "exit", e.Name)
			}
			s.Notify("exit_recovered", e.Name,
				fmt.Sprintf("解锁出口「%s」探测恢复正常。", e.Name))
		case err != nil && s.log != nil:
			s.log.Debug("unlock exit probe failed", "exit", e.Name, "failures", fails, "error", err)
		}
	}
	// Forget exits that no longer exist.
	st.mu.Lock()
	for id := range st.byID {
		if !seen[id] {
			delete(st.byID, id)
		}
	}
	st.mu.Unlock()
}

func probeSkipReason(kind string) string {
	switch kind {
	case ExitSOCKS, ExitHTTP:
		return ""
	case ExitWarp:
		return "WARP 只在节点内拨号，面板无法直接探测"
	case ExitImport:
		return "外部订阅出口只在节点内运行，面板无法直接探测"
	case ExitNode:
		return "本面板节点，看节点在线状态即可"
	case ExitDNS:
		return "DNS 解锁是解析器，不走代理探测"
	default:
		return "这类出口面板无法直接探测"
	}
}

// probeExit fetches the probe target through one SOCKS5/HTTP exit.
func probeExit(ctx context.Context, e Exit) error {
	transport := &http.Transport{
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	switch e.Kind {
	case ExitHTTP:
		u := &url.URL{Scheme: "http", Host: net.JoinHostPort(e.Server, strconv.Itoa(e.Port))}
		if e.Username != "" {
			u.User = url.UserPassword(e.Username, e.Password)
		}
		transport.Proxy = http.ProxyURL(u)
		transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	case ExitSOCKS:
		proxyAddr := net.JoinHostPort(e.Server, strconv.Itoa(e.Port))
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialSOCKS5(ctx, proxyAddr, addr, e.Username, e.Password)
		}
	default:
		return fmt.Errorf("kind %q is not probed", e.Kind)
	}
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, exitProbeTarget, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "veyra-panel-exit-probe")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return fmt.Errorf("probe target answered %s", resp.Status)
	}
	return nil
}

// dialSOCKS5 opens a TCP connection to addr through a SOCKS5 proxy, with
// optional username/password auth (RFC 1928/1929). Hand-rolled rather than
// x/net/proxy so the panel gains no new dependency for one probe.
func dialSOCKS5(ctx context.Context, proxyAddr, addr, username, password string) (net.Conn, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) {
		conn.Close()
		return nil, err
	}
	deadline := time.Now().Add(6 * time.Second)
	conn.SetDeadline(deadline)
	r := bufio.NewReader(conn)

	methods := []byte{0x00} // no auth
	if username != "" {
		methods = append(methods, 0x02) // username/password
	}
	if _, err := conn.Write(append([]byte{0x05, byte(len(methods))}, methods...)); err != nil {
		return fail(err)
	}
	head := make([]byte, 2)
	if _, err := io.ReadFull(r, head); err != nil {
		return fail(err)
	}
	if head[0] != 0x05 {
		return fail(fmt.Errorf("socks5: bad version %d", head[0]))
	}
	switch head[1] {
	case 0x00:
	case 0x02:
		if username == "" {
			return fail(fmt.Errorf("socks5: proxy demands auth, none configured"))
		}
		if len(username) > 255 || len(password) > 255 {
			return fail(fmt.Errorf("socks5: credentials too long"))
		}
		msg := []byte{0x01, byte(len(username))}
		msg = append(msg, username...)
		msg = append(msg, byte(len(password)))
		msg = append(msg, password...)
		if _, err := conn.Write(msg); err != nil {
			return fail(err)
		}
		if _, err := io.ReadFull(r, head); err != nil {
			return fail(err)
		}
		if head[1] != 0x00 {
			return fail(fmt.Errorf("socks5: auth rejected"))
		}
	default:
		return fail(fmt.Errorf("socks5: no acceptable auth method (%d)", head[1]))
	}

	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fail(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return fail(err)
	}
	req := []byte{0x05, 0x01, 0x00} // CONNECT
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return fail(fmt.Errorf("socks5: host too long"))
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(port))
	req = append(req, portBuf[:]...)
	if _, err := conn.Write(req); err != nil {
		return fail(err)
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(r, reply); err != nil {
		return fail(err)
	}
	if reply[1] != 0x00 {
		return fail(fmt.Errorf("socks5: connect refused (code %d)", reply[1]))
	}
	// Skip the bound address.
	var skip int
	switch reply[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		b, err := r.ReadByte()
		if err != nil {
			return fail(err)
		}
		skip = int(b)
	default:
		return fail(fmt.Errorf("socks5: bad address type %d", reply[3]))
	}
	if _, err := io.CopyN(io.Discard, r, int64(skip+2)); err != nil {
		return fail(err)
	}
	conn.SetDeadline(time.Time{})
	if r.Buffered() > 0 {
		// Bytes already read past the handshake belong to the tunnel.
		return &bufferedConn{Conn: conn, r: r}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// checkTrafficQuotas notifies once when a user's usage crosses 80% of their
// limit, and re-arms when it falls back below (a reset, a bigger plan).
// Nodes carry no traffic limit in the schema, so there is nothing to check
// on that side.
func (s *Service) checkTrafficQuotas() {
	users, err := s.Users()
	if err != nil {
		if s.log != nil {
			s.log.Warn("quota check", "error", err)
		}
		return
	}
	st := s.probeLedger()
	for _, u := range users {
		if u.TrafficLimit <= 0 {
			continue
		}
		pct := u.TrafficUsed * 100 / u.TrafficLimit
		st.mu.Lock()
		notified := st.quota[u.Name]
		if pct >= 80 && !notified {
			st.quota[u.Name] = true
		} else if pct < 80 && notified {
			delete(st.quota, u.Name)
		}
		st.mu.Unlock()
		if pct >= 80 && !notified {
			s.Notify("traffic_quota", u.Name,
				fmt.Sprintf("用户「%s」流量已用 %d%%（%d / %d 字节），接近上限。", u.Name, pct, u.TrafficUsed, u.TrafficLimit))
		}
	}
}
