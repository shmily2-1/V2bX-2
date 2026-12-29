//go:build tsubasa

package tsubasa

import (
	"context"
	"errors"
	"fmt"
	stdlog "log"
	"net"
	"sync"
	"time"

	"github.com/AFK-in-RL/tsubasa/crypto"
	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/shmily2-1/V2bX-2/api/panel"
	"github.com/shmily2-1/V2bX-2/common/format"
	"github.com/shmily2-1/V2bX-2/conf"
	vCore "github.com/shmily2-1/V2bX-2/core"
	"github.com/shmily2-1/V2bX-2/limiter"
	log "github.com/sirupsen/logrus"
)

// node owns one relay.Server. users is the authoritative peer set; every
// membership change rebuilds it and calls Users.Reload, which keeps unchanged
// sessions alive and closes removed ones.
type node struct {
	tag    string
	cancel context.CancelFunc
	conn   interface{ Close() error }
	users  *relay.Users
	runErr chan error

	mu       sync.Mutex
	uids     map[string]int    // uuid -> panel UID
	peerPSK  map[string][]byte // uuid -> derived key, cached: derivation is deliberately expensive
	pskCache string            // persistent PSK cache file; empty disables persistence
	pskDirty bool              // active UUID set or derived keys changed
	reported map[string][2]uint64
	final    map[string][2]uint64 // counters of removed users, drained once by the reporter
	finalUID map[string]int       // last panel UID of removed users, so their final bytes still reach the panel
	minBytes int64
	logger   *log.Entry
	closed   bool
}

func (t *Tsubasa) AddNode(tag string, info *panel.NodeInfo, config *conf.Options) error {
	if err := vCore.ValidateNode("tsubasa", info, config); err != nil {
		return err
	}
	t.nodesMu.Lock()
	defer t.nodesMu.Unlock()
	if t.closed {
		return fmt.Errorf("tsubasa core is closed")
	}
	if _, exists := t.nodes[tag]; exists {
		return fmt.Errorf("node %q already exists", tag)
	}
	cfg, err := relayConfig(info)
	if err != nil {
		return err
	}
	addr, err := listenAddr(config, info)
	if err != nil {
		return err
	}
	conn, err := relay.ListenWire(addr, cfg.Transport, false)
	if err != nil {
		return fmt.Errorf("tsubasa listen %s: %w", addr, err)
	}
	n := &node{
		tag:      tag,
		conn:     conn,
		users:    relay.NewUsers(),
		runErr:   make(chan error, 1),
		uids:     make(map[string]int),
		peerPSK:  loadPSKCache(config.TrafficStateDir),
		pskCache: pskCachePath(config.TrafficStateDir),
		reported: make(map[string][2]uint64),
		final:    make(map[string][2]uint64),
		finalUID: make(map[string]int),
		minBytes: config.ReportMinTraffic * 1024,
		logger:   t.logger.WithField("tag", tag),
	}
	cfg.Users = n.users
	cfg.Logger = stdlog.New(n.logger.WriterLevel(log.WarnLevel), "", 0)
	// Panel block rules are enforced where the server opens the target; the
	// default dialer also refuses loopback/link-local targets.
	cfg.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if err := checkRules(tag, network, address); err != nil {
			return nil, err
		}
		d := net.Dialer{Timeout: 10 * time.Second}
		return d.DialContext(ctx, network, address)
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	// relay.NewServer dials its UDP upstream for every new session even when
	// the client is streams-only; a discard address keeps that dial valid and
	// carries no traffic, since inner datagrams from such peers are dropped.
	discard := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}
	srv := relay.NewServer(conn, discard, cfg)
	go func() {
		err := srv.Run(ctx)
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		n.runErr <- err
	}()
	// Surface an immediate bind/config failure instead of reporting a node
	// that never served.
	select {
	case err := <-n.runErr:
		cancel()
		_ = conn.Close()
		if err == nil {
			err = fmt.Errorf("tsubasa server stopped immediately")
		}
		return err
	case <-time.After(150 * time.Millisecond):
	}
	t.nodes[tag] = n
	return nil
}

func checkRules(tag, network, address string) error {
	l, err := limiter.GetLimiter(tag)
	if err != nil {
		return nil // no limiter registered: nothing to enforce
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if l.CheckDomainRule(host) {
		return fmt.Errorf("tsubasa: target %s rejected by node rule", host)
	}
	if network == "udp" && l.CheckProtocolRule("udp") {
		return fmt.Errorf("tsubasa: udp rejected by node rule")
	}
	return nil
}

func (t *Tsubasa) DelNode(tag string) error {
	t.nodesMu.Lock()
	defer t.nodesMu.Unlock()
	return t.closeNode(tag)
}

// Caller holds nodesMu.
func (t *Tsubasa) closeNode(tag string) error {
	n, ok := t.nodes[tag]
	if !ok {
		return fmt.Errorf("node %q not found", tag)
	}
	n.mu.Lock()
	n.closed = true
	n.mu.Unlock()
	n.cancel()
	err := <-n.runErr
	closeErr := n.conn.Close()
	delete(t.nodes, tag)
	return errors.Join(err, closeErr)
}

// peers rebuilds the full peer list from the authoritative uuid set.
// Caller holds n.mu.
func (n *node) peers() []relay.Peer {
	peers := make([]relay.Peer, 0, len(n.uids))
	for uuid := range n.uids {
		psk, ok := n.peerPSK[uuid]
		if !ok {
			psk = crypto.DerivePSK(uuid)
			n.peerPSK[uuid] = psk
			n.pskDirty = true
		}
		peers = append(peers, relay.Peer{
			Name:        format.UserTag(n.tag, uuid),
			PSK:         psk,
			StreamsOnly: true,
		})
	}
	return peers
}
