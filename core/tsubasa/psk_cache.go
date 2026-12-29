//go:build tsubasa

package tsubasa

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const (
	pskCacheVersion  = 1
	pskCacheFilename = "tsubasa-psk-cache.json"
)

type pskCacheFile struct {
	Version int               `json:"version"`
	Keys    map[string]string `json:"keys"`
}

func pskCachePath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, pskCacheFilename)
}

// loadPSKCache restores keys derived by an earlier process. Derivation uses
// Argon2id with 64 MiB and four lanes per key; with thousands of panel users,
// redoing it after every restart leaves the node rejecting every handshake for
// many minutes. Corrupt or incomplete cache entries are ignored and derived
// again from the authoritative panel UUID list.
func loadPSKCache(dir string) map[string][]byte {
	keys := make(map[string][]byte)
	path := pskCachePath(dir)
	if path == "" {
		return keys
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return keys
	}
	var file pskCacheFile
	if json.Unmarshal(data, &file) != nil || file.Version != pskCacheVersion {
		return keys
	}
	for uuid, encoded := range file.Keys {
		psk, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(psk) == 32 {
			keys[uuid] = psk
		}
	}
	return keys
}

// savePSKCacheLocked writes only the current active users. Caller holds n.mu.
func (n *node) savePSKCacheLocked() error {
	if n.pskCache == "" {
		return nil
	}
	keys := make(map[string]string, len(n.uids))
	for uuid := range n.uids {
		if psk := n.peerPSK[uuid]; len(psk) == 32 {
			keys[uuid] = base64.StdEncoding.EncodeToString(psk)
		}
	}
	data, err := json.Marshal(pskCacheFile{Version: pskCacheVersion, Keys: keys})
	if err != nil {
		return err
	}
	dir := filepath.Dir(n.pskCache)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tsubasa-psk-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	// Windows does not replace an existing destination with Rename. The cache
	// is only an optimization, so a matching file is removed first there.
	if runtime.GOOS == "windows" {
		if err := os.Remove(n.pskCache); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(tmpName)
			return err
		}
	}
	if err := os.Rename(tmpName, n.pskCache); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// flushPSKCacheLocked persists newly derived or removed keys. Caller holds n.mu.
func (n *node) flushPSKCacheLocked() {
	if !n.pskDirty || n.pskCache == "" {
		return
	}
	if err := n.savePSKCacheLocked(); err != nil {
		n.logger.WithError(err).Warn("tsubasa: write PSK cache failed; keys remain in memory")
		return
	}
	n.pskDirty = false
}
