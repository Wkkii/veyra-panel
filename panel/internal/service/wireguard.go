package service

import (
	"crypto/ecdh"
	"time"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	"github.com/Zayvian/veyra-panel/internal/singbox"
	"github.com/Zayvian/veyra-panel/internal/store"
)

// WireGuard inbounds run as sing-box endpoints, not inbounds: one listener,
// one peer per allowed user. There is no per-user name on the wire, so
// traffic through it is not billed to a user and unlock rules (which match
// on the authenticated user) do not apply — it goes straight out. That is
// the price of the protocol; the panel says so where it offers it.
//
// A user's keypair is derived from credentials the panel already stores, so
// there is no extra secret to keep or rotate separately: rotating the user's
// Shadowsocks password rotates their WireGuard key with it. The derivation
// is one-way, so the private key in a subscription reveals nothing else.

func wgClamp(raw []byte) []byte {
	raw[0] &= 248
	raw[31] = (raw[31] & 127) | 64
	return raw
}

func wgKeypair(raw []byte) (priv, pub string, err error) {
	key, err := ecdh.X25519().NewPrivateKey(wgClamp(raw))
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()),
		base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// NewWGServerKeypair is a WireGuard inbound's own keypair.
func NewWGServerKeypair() (priv, pub string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	return wgKeypair(raw)
}

// WGUserKeypair derives a user's WireGuard keypair.
func WGUserKeypair(u *store.User) (priv, pub string) {
	sum := sha256.Sum256([]byte("veyra-wireguard:" + u.SSPassword + ":" + u.VlessUUID))
	priv, pub, _ = wgKeypair(sum[:])
	return priv, pub
}

// WGUserAddress is the tunnel address a user's peer is pinned to.
func WGUserAddress(u *store.User) string {
	return fmt.Sprintf("10.66.%d.%d", u.ID/250, u.ID%250+2)
}

const WGServerAddress = "10.66.0.1"

// wgEndpoint builds the endpoint a WireGuard inbound runs as: one peer per
// active user allowed on it, pinned to their tunnel address.
func (s *Service) wgEndpoint(in *store.Inbound, sb singbox.Inbound) (singbox.Endpoint, error) {
	users, err := s.st.Users()
	if err != nil {
		return singbox.Endpoint{}, err
	}
	restrictions, err := s.st.UserInboundMap()
	if err != nil {
		return singbox.Endpoint{}, err
	}
	now := time.Now()
	ep := singbox.Endpoint{
		Type: "wireguard", Tag: in.Tag, MTU: 1280,
		Address: []string{WGServerAddress + "/16"},
		PrivateKey: sb.WGPrivateKey, ListenPort: in.Port,
	}
	for _, u := range users {
		if !u.Active(now) {
			continue
		}
		if allowed, restricted := restrictions[u.ID]; restricted && !allowed[in.ID] {
			continue
		}
		_, pub := WGUserKeypair(u)
		ep.Peers = append(ep.Peers, singbox.EndpointPeer{
			PublicKey:  pub,
			AllowedIPs: []string{WGUserAddress(u) + "/32"},
		})
	}
	return ep, nil
}
