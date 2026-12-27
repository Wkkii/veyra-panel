package service

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Cloudflare WARP registration, following the wgcf pattern: generate an
// X25519 keypair locally, register the public key with Cloudflare's client
// API, and read back the assigned interface addresses and peer. The API is
// undocumented and versioned by path; if it moves, registration fails with
// the HTTP status and the operator can retry later. One exit is one device.

const warpAPIBase = "https://api.cloudflareclient.com/v0a2158"

type warpRegistration struct {
	PrivateKey string
	AddressV4  string
	AddressV6  string
	PeerKey    string
	Reserved   []int
	DeviceID   string
	Token      string
}

func registerWarp() (*warpRegistration, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	// WireGuard clamps the private key; do it before deriving anything so
	// the stored key is exactly the one the tunnel uses.
	raw := priv.Bytes()
	raw[0] &= 248
	raw[31] = (raw[31] & 127) | 64
	clamped, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return nil, err
	}
	pub := base64.StdEncoding.EncodeToString(clamped.PublicKey().Bytes())

	client := &http.Client{Timeout: 20 * time.Second}
	body, _ := json.Marshal(map[string]any{
		"key": pub, "install_id": "", "fcm_token": "",
		"tos":   time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"model": "PC", "serial_number": "", "locale": "en_US",
	})
	req, err := http.NewRequest(http.MethodPost, warpAPIBase+"/reg", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "okhttp/3.12.1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("WARP 注册请求失败: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("WARP 注册被拒绝（HTTP %d），稍后再试", resp.StatusCode)
	}
	var reg struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &reg); err != nil || reg.ID == "" || reg.Token == "" {
		return nil, fmt.Errorf("WARP 注册响应无法解析")
	}

	req, err = http.NewRequest(http.MethodGet, warpAPIBase+"/reg/"+reg.ID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+reg.Token)
	req.Header.Set("User-Agent", "okhttp/3.12.1")
	resp, err = client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("WARP 配置读取失败: %w", err)
	}
	defer resp.Body.Close()
	data, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("WARP 配置读取被拒绝（HTTP %d）", resp.StatusCode)
	}
	var cfg struct {
		Config struct {
			ClientID  string `json:"client_id"`
			Interface struct {
				Addresses struct {
					V4 string `json:"v4"`
					V6 string `json:"v6"`
				} `json:"addresses"`
			} `json:"interface"`
			Peers []struct {
				PublicKey string `json:"public_key"`
			} `json:"peers"`
		} `json:"config"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.Config.Peers) == 0 {
		return nil, fmt.Errorf("WARP 配置响应无法解析")
	}
	reservedRaw, err := base64.StdEncoding.DecodeString(cfg.Config.ClientID)
	if err != nil || len(reservedRaw) != 3 {
		return nil, fmt.Errorf("WARP client_id 无法解析")
	}
	return &warpRegistration{
		PrivateKey: base64.StdEncoding.EncodeToString(raw),
		AddressV4:  cfg.Config.Interface.Addresses.V4,
		AddressV6:  cfg.Config.Interface.Addresses.V6,
		PeerKey:    cfg.Config.Peers[0].PublicKey,
		Reserved:   []int{int(reservedRaw[0]), int(reservedRaw[1]), int(reservedRaw[2])},
		DeviceID:   reg.ID,
		Token:      reg.Token,
	}, nil
}
