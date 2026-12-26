//go:build tsubasa

package tsubasa

import (
	"errors"
	"sync"

	"github.com/shmily2-1/V2bX-2/conf"
	vCore "github.com/shmily2-1/V2bX-2/core"
	log "github.com/sirupsen/logrus"
)

var _ vCore.Core = (*Tsubasa)(nil)

func init() {
	vCore.RegisterCore("tsubasa", New)
}

// Tsubasa adapts the tsubasa relay server to the panel Core contract. Users
// are streams-only peers keyed by their panel UUID, so no TUN device, kernel
// routes or TLS certificates are involved.
type Tsubasa struct {
	nodesMu sync.RWMutex
	closed  bool
	nodes   map[string]*node
	logger  *log.Entry
}

func New(_ *conf.CoreConfig) (vCore.Core, error) {
	return &Tsubasa{
		nodes:  make(map[string]*node),
		logger: log.WithField("core", "tsubasa"),
	}, nil
}

func (t *Tsubasa) Protocols() []string { return []string{"tsubasa"} }

func (t *Tsubasa) Type() string { return "tsubasa" }

func (t *Tsubasa) Start() error { return nil }

func (t *Tsubasa) Close() error {
	t.nodesMu.Lock()
	defer t.nodesMu.Unlock()
	t.closed = true
	var errs []error
	for tag := range t.nodes {
		errs = append(errs, t.closeNode(tag))
	}
	return errors.Join(errs...)
}
