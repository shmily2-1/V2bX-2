//go:build tsubasa

package tsubasa

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/AFK-in-RL/tsubasa/crypto"
	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/AFK-in-RL/tsubasa/subscribe"
	"github.com/shmily2-1/V2bX-2/api/panel"
	"github.com/shmily2-1/V2bX-2/conf"
	vCore "github.com/shmily2-1/V2bX-2/core"
)

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	c.Close()
	return port
}

func freeUDPPortRange(t *testing.T, count int) int {
	t.Helper()
	seed := 20000 + int(time.Now().UnixNano()%20000)
	for attempt := 0; attempt < 1000; attempt++ {
		base := 20000 + ((seed - 20000 + attempt*count) % 40000)
		if base+count-1 > 65535 {
			continue
		}
		conns := make([]*net.UDPConn, 0, count)
		ok := true
		for i := 0; i < count; i++ {
			c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: base + i})
			if err != nil {
				ok = false
				break
			}
			conns = append(conns, c)
		}
		for _, c := range conns {
			_ = c.Close()
		}
		if ok {
			return base
		}
	}
	t.Fatal("no free contiguous UDP port range")
	return 0
}

func tcpEcho(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return l.Addr().String()
}

func startNode(t *testing.T, tag string) (*Tsubasa, *panel.NodeInfo, int) {
	t.Helper()
	port := freeUDPPort(t)
	coreIface, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine := coreIface.(*Tsubasa)
	info := &panel.NodeInfo{
		Type:   "tsubasa",
		Common: &panel.CommonNode{ServerPort: port},
		Tsubasa: &panel.TsubasaNode{
			Transport:  "udp",
			Masquerade: "none",
			FEC:        false,
		},
	}
	opts := &conf.Options{ListenIP: "127.0.0.1"}
	if err := engine.AddNode(tag, info, opts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	return engine, info, port
}

func dialClient(t *testing.T, port int, uuid string) (*relay.Client, context.CancelFunc) {
	t.Helper()
	local, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	cfg := relay.Config{PSK: crypto.DerivePSK(uuid), Streams: true, MaxWire: 1452}
	client := relay.NewClient(local, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}, cfg, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := client.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	return client, cancel
}

func TestTsubasaStreamRoundTripAndAccounting(t *testing.T) {
	tag := "tsubasa-roundtrip"
	engine, info, port := startNode(t, tag)
	uuid := "11111111-2222-3333-4444-555555555555"
	if _, err := engine.AddUsers(&vCore.AddUsersParams{
		Tag: tag, NodeInfo: info,
		Users: []panel.UserInfo{{Id: 42, Uuid: uuid}},
	}); err != nil {
		t.Fatal(err)
	}
	client, cancel := dialClient(t, port, uuid)
	defer cancel()
	echo := tcpEcho(t)
	stream, err := client.OpenStream(echo)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("tsubasa-stream-roundtrip-payload")
	if _, err := stream.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = stream.SetReadDeadline(time.Now().Add(8 * time.Second))
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(stream, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch: %q", got)
	}
	stream.Close()

	deadline := time.Now().Add(5 * time.Second)
	var traffic []panel.UserTraffic
	for time.Now().Before(deadline) {
		traffic, err = engine.GetUserTrafficSlice(tag, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(traffic) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(traffic) != 1 || traffic[0].UID != 42 || traffic[0].Upload <= 0 || traffic[0].Download <= 0 {
		t.Fatalf("unexpected traffic: %+v", traffic)
	}
}

func TestTsubasaRevokeClosesAccess(t *testing.T) {
	tag := "tsubasa-revoke"
	engine, info, port := startNode(t, tag)
	uuid := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	user := panel.UserInfo{Id: 7, Uuid: uuid}
	if _, err := engine.AddUsers(&vCore.AddUsersParams{Tag: tag, NodeInfo: info, Users: []panel.UserInfo{user}}); err != nil {
		t.Fatal(err)
	}
	if err := engine.DelUsers([]panel.UserInfo{user}, tag, info); err != nil {
		t.Fatal(err)
	}
	local, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	cfg := relay.Config{PSK: crypto.DerivePSK(uuid), Streams: true, MaxWire: 1452}
	client := relay.NewClient(local, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}, cfg, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if err := client.Start(ctx); err == nil {
		t.Fatal("revoked credential still connected")
	}
}

func TestTsubasaUsersAboveOldLimit(t *testing.T) {
	tag := "tsubasa-many-users"
	engine, info, _ := startNode(t, tag)
	const total = 128
	users := make([]panel.UserInfo, total)
	n, err := engine.node(tag)
	if err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	for i := range users {
		users[i] = panel.UserInfo{Id: i + 1, Uuid: fmt.Sprintf("00000000-0000-0000-0000-%012d", i+1)}
		psk := make([]byte, 32)
		psk[0], psk[1] = byte(i), byte(i>>8)
		n.peerPSK[users[i].Uuid] = psk
	}
	n.mu.Unlock()
	added, err := engine.AddUsers(&vCore.AddUsersParams{Tag: tag, NodeInfo: info, Users: users})
	if err != nil {
		t.Fatalf("adding more than the old 64-user limit failed: %v", err)
	}
	if added != total {
		t.Fatalf("added = %d, want %d", added, total)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.uids) != total {
		t.Fatalf("users = %d, want %d", len(n.uids), total)
	}
}

func TestTsubasaPSKCacheSurvivesRestart(t *testing.T) {
	tag := "tsubasa-psk-cache"
	dir := t.TempDir()
	uuid := "22222222-3333-4444-5555-666666666666"
	info := &panel.NodeInfo{
		Type:   "tsubasa",
		Common: &panel.CommonNode{ServerPort: freeUDPPort(t)},
		Tsubasa: &panel.TsubasaNode{
			Transport:  "udp",
			Masquerade: "none",
			FEC:        false,
		},
	}
	opts := &conf.Options{ListenIP: "127.0.0.1", TrafficStateDir: dir}
	start := func() *Tsubasa {
		coreIface, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		engine := coreIface.(*Tsubasa)
		if err := engine.AddNode(tag, info, opts); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = engine.Close() })
		return engine
	}
	engine := start()
	if _, err := engine.AddUsers(&vCore.AddUsersParams{
		Tag: tag, NodeInfo: info,
		Users: []panel.UserInfo{{Id: 9, Uuid: uuid}},
	}); err != nil {
		t.Fatal(err)
	}
	if psk := loadPSKCache(dir)[uuid]; len(psk) != 32 {
		t.Fatalf("PSK cache was not written: len=%d", len(psk))
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	info.Common.ServerPort = freeUDPPort(t)
	engine = start()
	n, err := engine.node(tag)
	if err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	psk := n.peerPSK[uuid]
	n.mu.Unlock()
	if len(psk) != 32 {
		t.Fatalf("PSK cache was not loaded on restart: len=%d", len(psk))
	}
}

func TestTsubasaConfigMapping(t *testing.T) {
	info := &panel.NodeInfo{Type: "tsubasa", Tsubasa: &panel.TsubasaNode{Transport: "udp", Masquerade: "tls", SNI: "example.com"}}
	if _, err := relayConfig(info); err == nil {
		t.Fatal("tls look must require faketcp")
	}
	info.Tsubasa.Transport = "faketcp"
	if cfg, err := relayConfig(info); err != nil || cfg.Look != "tls" || cfg.LookName != "example.com" {
		t.Fatalf("unexpected mapping: %+v %v", cfg, err)
	}
	info.Tsubasa = &panel.TsubasaNode{Transport: "faketcp", Masquerade: "quic", SNI: "example.com"}
	if _, err := relayConfig(info); err == nil {
		t.Fatal("quic look with faketcp must be rejected; use tls")
	}
	info.Tsubasa = &panel.TsubasaNode{Transport: "auto", Masquerade: "quic", SNI: "example.com"}
	if cfg, err := relayConfig(info); err != nil || cfg.Transport != "auto" || cfg.Look != "quic" {
		t.Fatalf("unexpected auto/quic mapping: %+v %v", cfg, err)
	}
	info.Tsubasa = &panel.TsubasaNode{Transport: "udp", Masquerade: "quic", SNI: ""}
	if cfg, err := relayConfig(info); err != nil || cfg.Look != "quic" || cfg.LookName != "" {
		t.Fatalf("quic look with auto-selected site: %+v %v", cfg, err)
	}
	info.Tsubasa = &panel.TsubasaNode{Transport: "faketcp", Masquerade: "tls", SNI: ""}
	if cfg, err := relayConfig(info); err != nil || cfg.Look != "tls" || cfg.LookName != "" {
		t.Fatalf("tls look with auto-selected site: %+v %v", cfg, err)
	}
}

func TestTsubasa31333ShareLinkHints(t *testing.T) {
	uri := "tsubasa://user-id@example.com:15300?transport=faketcp-auto&look=quic&sni=www.example.com&hello=browser#Node"
	node, err := subscribe.ParseURI(uri)
	if err != nil {
		t.Fatalf("v313.33 link rejected: %v", err)
	}
	if node.Transport != "faketcp-auto" || node.Look != "quic" ||
		node.SNI != "www.example.com" || node.Hello != "browser" {
		t.Fatalf("unexpected parsed v313.33 node: %+v", node)
	}
	node, err = subscribe.ParseURI("tsubasa://user-id@example.com:15300?look=quic&hello=browser#AutoSite")
	if err != nil || node.Look != "quic" || node.SNI != "" || node.Hello != "browser" {
		t.Fatalf("v313.33 auto-selected site link: %+v %v", node, err)
	}
	if _, err := subscribe.ParseURI("tsubasa://user-id@example.com:15300?transport=auto"); err == nil {
		t.Fatal("upstream parser should reject transport=auto; subscriptions must map it to faketcp-auto")
	}
}

func TestTsubasaListenAddrPortRange(t *testing.T) {
	config := &conf.Options{ListenIP: "127.0.0.1"}
	cases := []struct {
		name   string
		port   int
		ports  string
		want   string
		bad    bool
	}{
		{name: "single", port: 15300, want: "127.0.0.1:15300"},
		{name: "range", port: 20000, ports: "20000-20063", want: "127.0.0.1:20000-20063"},
		{name: "single in ports", port: 20000, ports: "20000", want: "127.0.0.1:20000"},
		{name: "too many", port: 20000, ports: "20000-20064", bad: true},
		{name: "reversed", port: 20000, ports: "20010-20000", bad: true},
		{name: "comma list", port: 20000, ports: "20000-20003,20005", bad: true},
		{name: "mismatched start", port: 20001, ports: "20000-20003", bad: true},
		{name: "invalid server_port", port: 0, want: "", bad: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := &panel.NodeInfo{
				Type:   "tsubasa",
				Common: &panel.CommonNode{ServerPort: tc.port},
				Tsubasa: &panel.TsubasaNode{Transport: "auto", Masquerade: "quic", Ports: tc.ports},
			}
			got, err := listenAddr(config, info)
			if tc.bad {
				if err == nil {
					t.Fatalf("listenAddr(%d, %q) = %q, want error", tc.port, tc.ports, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("listenAddr(%d, %q) = %q, %v; want %q", tc.port, tc.ports, got, err, tc.want)
			}
		})
	}
}

func TestTsubasaUDPPortRangeRoundTrip(t *testing.T) {
	const count = 3
	base := freeUDPPortRange(t, count)
	tag := "tsubasa-range-roundtrip"
	engineIface, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine := engineIface.(*Tsubasa)
	t.Cleanup(func() { _ = engine.Close() })
	info := &panel.NodeInfo{
		Type:   "tsubasa",
		Common: &panel.CommonNode{ServerPort: base},
		Tsubasa: &panel.TsubasaNode{
			Transport:  "udp",
			Masquerade: "none",
			Ports:      fmt.Sprintf("%d-%d", base, base+count-1),
			FEC:        false,
		},
	}
	opts := &conf.Options{ListenIP: "127.0.0.1"}
	if err := engine.AddNode(tag, info, opts); err != nil {
		t.Fatal(err)
	}
	uuid := "11111111-2222-3333-4444-555555555555"
	if _, err := engine.AddUsers(&vCore.AddUsersParams{
		Tag: tag, NodeInfo: info, Users: []panel.UserInfo{{Id: 42, Uuid: uuid}},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: base + i})
		if err == nil {
			_ = c.Close()
			t.Fatalf("port %d was not bound by the tsubasa range listener", base+i)
		}
	}
	local, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	cfg := relay.Config{PSK: crypto.DerivePSK(uuid), Streams: true, MaxWire: 1452, Transport: "udp"}
	client := relay.NewClient(local, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: base}, cfg, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	echo := tcpEcho(t)
	stream, err := client.OpenStream(echo)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("tsubasa-port-range-roundtrip")
	if _, err := stream.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = stream.SetReadDeadline(time.Now().Add(8 * time.Second))
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(stream, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch: got %q", got)
	}
	_ = stream.Close()
}
