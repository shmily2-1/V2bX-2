package conf

import (
	"encoding/json"
	"testing"
)

func TestConf_LoadFromPath(t *testing.T) {
	c := New()
	if err := c.LoadFromPath("../example/config.json"); err != nil {
		t.Fatal(err)
	}
}

func TestConf_MissingFile(t *testing.T) {
	c := New()
	if err := c.LoadFromPath(t.TempDir() + "/missing.json"); err == nil {
		t.Fatal("expected an error for a missing configuration")
	}
}

func TestNodeConfigDefaultAPITimeout(t *testing.T) {
	var c NodeConfig
	if err := json.Unmarshal([]byte(`{"ApiHost":"http://127.0.0.1","ApiKey":"test","NodeID":269,"NodeType":"tsubasa"}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.ApiConfig.Timeout != 120 {
		t.Fatalf("default API timeout = %d, want 120", c.ApiConfig.Timeout)
	}
}
