//go:build tsubasa

package tsubasa

import (
	"crypto/rand"
	"fmt"
	"net"
	"strconv"

	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/shmily2-1/V2bX-2/api/panel"
	"github.com/shmily2-1/V2bX-2/conf"
)

// relayConfig maps the panel's tsubasa node fields onto relay.Config.
// Masquerade modes are exclusive per upstream config.go: a QUIC/TLS look
// replaces obfuscation, and the TLS look requires fake-TCP.
func relayConfig(info *panel.NodeInfo) (relay.Config, error) {
	// 1452 is the upstream CLI default: the largest UDP payload that stays
	// under IPv4 fragmentation on typical 1500-byte MTU paths.
	cfg := relay.Config{Streams: true, MaxWire: 1452}
	// The shared key keeps Config.Validate happy before any peer exists. It is
	// random and never leaves the process, so no client can authenticate with it.
	var shared [32]byte
	if _, err := rand.Read(shared[:]); err != nil {
		return cfg, fmt.Errorf("tsubasa: generate shared key: %w", err)
	}
	cfg.PSK = shared[:]
	n := info.Tsubasa
	switch n.Transport {
	case "", "udp":
		cfg.Transport = "udp"
	case "faketcp", "auto":
		cfg.Transport = n.Transport
	default:
		return cfg, fmt.Errorf("tsubasa: invalid transport %q", n.Transport)
	}
	switch n.Masquerade {
	case "", "quic":
		if cfg.Transport == "faketcp" {
			return cfg, fmt.Errorf("tsubasa: masquerade quic requires transport udp or auto; use masquerade tls with faketcp")
		}
		cfg.Look = "quic"
	case "tls":
		if cfg.Transport != "faketcp" {
			return cfg, fmt.Errorf("tsubasa: masquerade tls requires transport faketcp")
		}
		cfg.Look = "tls"
	case "obfs-tls":
		cfg.Obfs = true
		cfg.ObfsPrefix = "tls"
	case "none":
	default:
		return cfg, fmt.Errorf("tsubasa: invalid masquerade %q", n.Masquerade)
	}
	if cfg.Look != "" {
		if n.SNI == "" {
			return cfg, fmt.Errorf("tsubasa: masquerade %q requires sni", n.Masquerade)
		}
		cfg.LookName = n.SNI
	}
	cfg.LookTarget = n.LookTarget
	cfg.FEC.Enabled = n.FEC
	if n.FECTarget != 0 {
		if n.FECTarget < 0 || n.FECTarget >= 1 {
			return cfg, fmt.Errorf("tsubasa: fec_target %v out of range [0,1)", n.FECTarget)
		}
		cfg.FEC.ResidualTarget = n.FECTarget
	}
	cfg.FEC.HARQ = true
	return cfg, cfg.Validate()
}

func listenAddr(config *conf.Options, info *panel.NodeInfo) string {
	host := config.ListenIP
	if host == "" {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, strconv.Itoa(info.Common.ServerPort))
}
