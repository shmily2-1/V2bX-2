//go:build tsubasa

package tsubasa

import (
	"fmt"
	"strings"

	"github.com/AFK-in-RL/tsubasa/relay"
	"github.com/shmily2-1/V2bX-2/api/panel"
	"github.com/shmily2-1/V2bX-2/common/format"
	vCore "github.com/shmily2-1/V2bX-2/core"
)

func (t *Tsubasa) node(tag string) (*node, error) {
	t.nodesMu.RLock()
	defer t.nodesMu.RUnlock()
	n, ok := t.nodes[tag]
	if !ok {
		return nil, fmt.Errorf("node %q not found", tag)
	}
	return n, nil
}

func (t *Tsubasa) AddUsers(p *vCore.AddUsersParams) (int, error) {
	n, err := t.node(p.Tag)
	if err != nil {
		return 0, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return 0, fmt.Errorf("node %q is closed", p.Tag)
	}
	next := make(map[string]int, len(n.uids)+len(p.Users))
	for uuid, uid := range n.uids {
		next[uuid] = uid
	}
	for _, u := range p.Users {
		next[u.Uuid] = u.Id
	}
	if len(next) > relay.MaxClients {
		return 0, fmt.Errorf("tsubasa node %q supports at most %d users, panel assigned %d; split the node", p.Tag, relay.MaxClients, len(next))
	}
	n.uids = next
	if _, err := n.users.Reload(n.peers()); err != nil {
		return 0, fmt.Errorf("tsubasa reload users: %w", err)
	}
	return len(p.Users), nil
}

func (t *Tsubasa) DelUsers(users []panel.UserInfo, tag string, _ *panel.NodeInfo) error {
	n, err := t.node(tag)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, u := range users {
		if uid, ok := n.uids[u.Uuid]; ok {
			n.finalUID[u.Uuid] = uid
		}
		delete(n.uids, u.Uuid)
		delete(n.peerPSK, u.Uuid)
	}
	res, err := n.users.Reload(n.peers())
	if err != nil {
		return fmt.Errorf("tsubasa reload users: %w", err)
	}
	// Removed users' final byte counts must reach the panel once; keep the
	// unreported delta so GetUserTrafficSlice drains it after the reload.
	for _, st := range res.Final {
		uuid := strings.TrimPrefix(st.Name, format.UserTag(tag, ""))
		prev := n.reported[st.Name]
		up, down := st.FromClient-prev[0], st.ToClient-prev[1]
		if up > 0 || down > 0 {
			f := n.final[uuid]
			n.final[uuid] = [2]uint64{f[0] + up, f[1] + down}
		}
		delete(n.reported, st.Name)
	}
	return nil
}

// GetUserTrafficSlice reports deltas of the cumulative wire byte counters
// (including FEC repair traffic) since the previous call, matching the
// other cores' report semantics.
func (t *Tsubasa) GetUserTrafficSlice(tag string, reset bool) ([]panel.UserTraffic, error) {
	n, err := t.node(tag)
	if err != nil {
		return nil, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []panel.UserTraffic
	for _, st := range n.users.Users() {
		uuid := strings.TrimPrefix(st.Name, format.UserTag(tag, ""))
		uid, ok := n.uids[uuid]
		if !ok || uid == 0 {
			continue
		}
		prev := n.reported[st.Name]
		up, down := st.FromClient-prev[0], st.ToClient-prev[1]
		if int64(up+down) > n.minBytes || (reset && up+down > 0) {
			n.reported[st.Name] = [2]uint64{st.FromClient, st.ToClient}
			out = append(out, panel.UserTraffic{UID: uid, Upload: int64(up), Download: int64(down)})
		}
	}
	for uuid, f := range n.final {
		uid := n.uids[uuid]
		if uid == 0 {
			// The panel UID is gone with the user; report under the last known
			// UID captured at removal time instead of dropping the bytes.
			uid = n.finalUID[uuid]
		}
		if uid != 0 && (f[0]+f[1] > 0) {
			out = append(out, panel.UserTraffic{UID: uid, Upload: int64(f[0]), Download: int64(f[1])})
		}
		delete(n.final, uuid)
		delete(n.finalUID, uuid)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
