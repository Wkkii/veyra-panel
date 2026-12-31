package service

import (
	"net"
	"strconv"
	"strings"

	"github.com/Zayvian/veyra-panel/internal/singbox"
)

// applyTrojan sets the Trojan-only fallback: the plain HTTP site a
// connection that does not authenticate is handed to, decrypted. With a
// real certificate for the SNI and a real site behind it, the port answers
// a browser or prober exactly like the website it claims to be.
//
// ALPN is narrowed to http/1.1 while a fallback is set: the fallback server
// speaks plain HTTP/1.1, and an h2 stream handed to it would be gibberish.
// Trojan clients do not care which ALPN they negotiate.
func applyTrojan(in *singbox.Inbound, fallback string) error {
	fallback = strings.TrimSpace(fallback)
	if fallback == "" {
		in.Fallback = nil
		if in.TLS != nil {
			in.TLS.ALPN = []string{"h2", "http/1.1"}
		}
		return nil
	}
	host, portStr, err := net.SplitHostPort(fallback)
	if err != nil || host == "" {
		return invalid("fallback must be host:port like 127.0.0.1:8081")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return invalid("fallback port %q out of range", portStr)
	}
	in.Fallback = &singbox.Fallback{Server: host, ServerPort: port}
	if in.TLS != nil {
		in.TLS.ALPN = []string{"http/1.1"}
	}
	return nil
}
