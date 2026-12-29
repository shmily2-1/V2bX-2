//go:build tsubasa

package tsubasa

import (
	"crypto/rand"
	"fmt"
	"net"
	"strconv"
	"strings"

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

const maxTsubasaPorts = 64

func parsePortRange(value string) (first, last int, err error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 11 {
		return 0, 0, fmt.Errorf("tsubasa: invalid ports range %q", value)
	}
	parts := strings.Split(value, "-")
	if len(parts) > 2 {
		return 0, 0, fmt.Errorf("tsubasa: invalid ports range %q", value)
	}
	parse := func(text string) (int, error) {
		if text == "" || len(text) > 5 {
			return 0, fmt.Errorf("tsubasa: invalid ports range %q", value)
		}
		for _, ch := range text {
			if ch < '0' || ch > '9' {
				return 0, fmt.Errorf("tsubasa: invalid ports range %q", value)
			}
		}
		port, err := strconv.Atoi(text)
		if err != nil || port < 1 || port > 65535 {
			return 0, fmt.Errorf("tsubasa: invalid ports range %q", value)
		}
		return port, nil
	}
	first, err = parse(parts[0])
	if err != nil {
		return 0, 0, err
	}
	last = first
	if len(parts) == 2 {
		last, err = parse(parts[1])
		if err != nil {
			return 0, 0, err
		}
	}
	if first > last {
		return 0, 0, fmt.Errorf("tsubasa: ports range %q is reversed", value)
	}
	if last-first+1 > maxTsubasaPorts {
		return 0, 0, fmt.Errorf("tsubasa: ports range %d-%d exceeds %d ports", first, last, maxTsubasaPorts)
	}
	return first, last, nil
}

func listenAddr(config *conf.Options, info *panel.NodeInfo) (string, error) {
	host := config.ListenIP
	if host == "" {
		host = "0.0.0.0"
	}
	port := info.Common.ServerPort
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("tsubasa: server_port %d is out of range", port)
	}
	if info.Tsubasa != nil {
		raw := strings.TrimSpace(info.Tsubasa.Ports)
		if raw != "" {
			first, last, err := parsePortRange(raw)
			if err != nil {
				return "", err
			}
			if first != port {
				return "", fmt.Errorf("tsubasa: ports range %d-%d must start at server_port %d", first, last, port)
			}
			if first == last {
				return net.JoinHostPort(host, strconv.Itoa(first)), nil
			}
			return net.JoinHostPort(host, fmt.Sprintf("%d-%d", first, last)), nil
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}
