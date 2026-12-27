package service

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Zayvian/veyra-panel/internal/singbox"
)

// External subscription import: fetch a subscription the operator is entitled
// to use, pick one proxy from it, and store that proxy as an exit outbound.
// The subscription URL and the proxy credentials live only in the panel
// database and in node configs; they are never rendered back into a page or
// handed to panel users, who only ever see this panel's own nodes. Routing
// to it is the ordinary unlock routing, including per-user scoping.
//
// Saving the exit again re-fetches and re-picks, which is the refresh path.

type clashImportProxy struct {
	Name     string `yaml:"name"`
	Type     string `yaml:"type"`
	Server   string `yaml:"server"`
	Port     int    `yaml:"port"`
	UUID     string `yaml:"uuid"`
	Password string `yaml:"password"`
	Cipher   string `yaml:"cipher"`
	AlterID  int    `yaml:"alterId"`
	Flow     string `yaml:"flow"`
	Network  string `yaml:"network"`
	TLS      bool   `yaml:"tls"`
	SNI      string `yaml:"servername"`
	AnySN    string `yaml:"sni"`
	Username string `yaml:"username"`
	SkipCert bool   `yaml:"skip-cert-verify"`
	FP       string `yaml:"client-fingerprint"`
	Reality  *struct {
		PublicKey string `yaml:"public-key"`
		ShortID   string `yaml:"short-id"`
	} `yaml:"reality-opts"`
}

func fetchImportExit(rawURL, wantName string) (*singbox.Outbound, string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, "", invalid("订阅链接要填完整的 http(s) 地址")
	}
	client := &http.Client{Timeout: 25 * time.Second}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	// Ask for the Clash form: it is the one format nearly every provider
	// serves and the one this parser reads best.
	req.Header.Set("User-Agent", "ClashMeta/1.19")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("订阅拉取失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("订阅拉取被拒绝（HTTP %d）", resp.StatusCode)
	}
	return parseImportSubscription(body, wantName)
}

func parseImportSubscription(body []byte, wantName string) (*singbox.Outbound, string, error) {
	text := strings.TrimSpace(string(body))
	// Clash YAML form.
	var doc struct {
		Proxies []clashImportProxy `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(body, &doc); err == nil && len(doc.Proxies) > 0 {
		for _, p := range doc.Proxies {
			if wantName != "" && p.Name != wantName {
				continue
			}
			out, err := clashProxyToOutbound(p)
			if err != nil {
				if wantName != "" {
					return nil, "", err
				}
				continue
			}
			return out, p.Name, nil
		}
		return nil, "", invalid("订阅里没有可用的节点（或名字对不上）")
	}
	// Base64 URI list form.
	if decoded, err := base64.StdEncoding.DecodeString(text); err == nil {
		text = string(decoded)
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out, name, err := uriToOutbound(line)
		if err != nil {
			continue
		}
		if wantName != "" && name != wantName {
			continue
		}
		return out, name, nil
	}
	return nil, "", invalid("订阅里没有可用的节点（或名字对不上）")
}

func clashProxyToOutbound(p clashImportProxy) (*singbox.Outbound, error) {
	out := &singbox.Outbound{Server: p.Server, ServerPort: p.Port}
	sni := p.SNI
	if sni == "" {
		sni = p.AnySN
	}
	tls := func(alpn ...string) *singbox.OutboundTLS {
		t := &singbox.OutboundTLS{Enabled: true, ServerName: sni, Insecure: p.SkipCert, ALPN: alpn}
		if p.FP != "" {
			t.UTLS = &singbox.UTLS{Enabled: true, Fingerprint: p.FP}
		}
		if p.Reality != nil {
			t.Reality = &singbox.OutboundReality{Enabled: true, PublicKey: p.Reality.PublicKey, ShortID: p.Reality.ShortID}
			if t.UTLS == nil {
				t.UTLS = &singbox.UTLS{Enabled: true, Fingerprint: "chrome"}
			}
		}
		return t
	}
	switch p.Type {
	case "ss":
		out.Type, out.Method, out.Password = "shadowsocks", p.Cipher, p.Password
	case "vless":
		out.Type, out.UUID, out.Flow = "vless", p.UUID, p.Flow
		out.TLS = tls()
	case "vmess":
		out.Type, out.UUID, out.Security, out.AlterID = "vmess", p.UUID, "auto", p.AlterID
		if p.TLS {
			out.TLS = tls()
		}
	case "trojan":
		out.Type, out.Password = "trojan", p.Password
		out.TLS = tls("h2", "http/1.1")
	case "anytls":
		out.Type, out.Password = "anytls", p.Password
		out.TLS = tls()
	case "hysteria2", "tuic":
		out.Type, out.Password = p.Type, p.Password
		out.TLS = tls("h3")
		if p.Type == "tuic" {
			out.UUID = p.UUID
			out.CongestionControl = "bbr"
		}
	case "socks5":
		out.Type, out.Version, out.Username, out.Password = "socks", "5", p.Username, p.Password
	case "http":
		out.Type, out.Username, out.Password = "http", p.Username, p.Password
	default:
		return nil, invalid("不支持导入的节点类型 %q", p.Type)
	}
	if out.Server == "" || out.ServerPort == 0 {
		return nil, invalid("节点 %s 缺服务器或端口", p.Name)
	}
	return out, nil
}

func uriToOutbound(line string) (*singbox.Outbound, string, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, "", err
	}
	name, _ := url.QueryUnescape(u.Fragment)
	port, _ := strconv.Atoi(u.Port())
	out := &singbox.Outbound{Server: u.Hostname(), ServerPort: port}
	q := u.Query()
	sni := q.Get("sni")
	insecure := q.Get("insecure") == "1" || q.Get("allowInsecure") == "1"
	tls := func(alpn ...string) *singbox.OutboundTLS {
		t := &singbox.OutboundTLS{Enabled: true, ServerName: sni, Insecure: insecure, ALPN: alpn}
		if fp := q.Get("fp"); fp != "" {
			t.UTLS = &singbox.UTLS{Enabled: true, Fingerprint: fp}
		}
		if q.Get("security") == "reality" {
			t.Reality = &singbox.OutboundReality{Enabled: true, PublicKey: q.Get("pbk"), ShortID: q.Get("sid")}
			if t.UTLS == nil {
				t.UTLS = &singbox.UTLS{Enabled: true, Fingerprint: "chrome"}
			}
		}
		return t
	}
	switch u.Scheme {
	case "ss":
		raw, err := base64.RawURLEncoding.DecodeString(u.User.Username())
		if err != nil {
			return nil, "", err
		}
		method, password, ok := strings.Cut(string(raw), ":")
		if !ok {
			return nil, "", fmt.Errorf("bad ss link")
		}
		out.Type, out.Method, out.Password = "shadowsocks", method, password
	case "vless":
		out.Type, out.UUID, out.Flow = "vless", u.User.Username(), q.Get("flow")
		out.TLS = tls()
	case "trojan":
		pw, _ := url.QueryUnescape(u.User.Username())
		out.Type, out.Password = "trojan", pw
		out.TLS = tls("h2", "http/1.1")
	case "anytls":
		pw, _ := url.QueryUnescape(u.User.Username())
		out.Type, out.Password = "anytls", pw
		out.TLS = tls()
	case "hysteria2", "tuic":
		out.Type = u.Scheme
		out.TLS = tls("h3")
		if u.Scheme == "tuic" {
			out.UUID = u.User.Username()
			out.Password, _ = u.User.Password()
			out.CongestionControl = "bbr"
		} else {
			out.Password, _ = url.QueryUnescape(u.User.Username())
		}
	case "vmess":
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "vmess://"))
		if err != nil {
			return nil, "", err
		}
		var v map[string]string
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, "", err
		}
		out.Type, out.UUID, out.Security = "vmess", v["id"], "auto"
		out.Server = v["add"]
		out.ServerPort, _ = strconv.Atoi(v["port"])
		name = v["ps"]
		if v["tls"] == "tls" {
			sni = v["sni"]
			out.TLS = tls()
		}
	default:
		return nil, "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	if out.Server == "" || out.ServerPort == 0 {
		return nil, "", fmt.Errorf("missing server/port")
	}
	return out, name, nil
}
