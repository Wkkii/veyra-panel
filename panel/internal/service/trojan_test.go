package service

import (
	"testing"

	"github.com/Zayvian/veyra-panel/internal/store"
)

func TestTrojanFallback(t *testing.T) {
	svc := newTestService(t)
	node, _, err := svc.CreateNode("hk", "hk.example.com", "HK")
	if err != nil {
		t.Fatal(err)
	}
	in, err := svc.CreateInbound(node.ID, InboundSpec{Protocol: store.ProtoTrojan,
		Tag: "t", Port: 8550, ServerName: "hk.example.com",
		CertPath: "/opt/skysbx/trojan-cert.pem", KeyPath: "/opt/skysbx/trojan-key.pem",
		Fallback: "127.0.0.1:8081"})
	if err != nil {
		t.Fatal(err)
	}
	sb, _ := ParseConfig(in)
	if sb.Fallback == nil || sb.Fallback.Server != "127.0.0.1" || sb.Fallback.ServerPort != 8081 {
		t.Fatalf("fallback = %+v", sb.Fallback)
	}
	if len(sb.TLS.ALPN) != 1 || sb.TLS.ALPN[0] != "http/1.1" {
		t.Fatalf("alpn = %v", sb.TLS.ALPN)
	}
	edited, err := svc.EditInbound(in.ID, InboundEdit{Port: 8550,
		ServerName: "hk.example.com", CertPath: "/opt/skysbx/trojan-cert.pem",
		KeyPath: "/opt/skysbx/trojan-key.pem", Fallback: ""})
	if err != nil {
		t.Fatal(err)
	}
	if sb, _ = ParseConfig(edited); sb.Fallback != nil {
		t.Fatalf("fallback after clearing = %+v", sb.Fallback)
	}
	if _, err := svc.EditInbound(in.ID, InboundEdit{Port: 8550,
		ServerName: "hk.example.com", Fallback: "not-a-hostport"}); err == nil {
		t.Fatal("bad fallback accepted")
	}
}
