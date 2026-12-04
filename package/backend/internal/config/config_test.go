package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCreateAndSave(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.Port != 6170 || !c.Server.OpenBrowser || c.Library.Path != filepath.Join(dir, "data") {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	c.Server.LAN = true
	c.Performance.Parallelism = 4
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	actual, err := Load(dir)
	if err != nil || actual != c {
		t.Fatalf("config round trip: %v %v", actual, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "#") || !strings.Contains(string(data), "端口") {
		t.Fatal("missing annotated config")
	}
}
func TestRejectMalformedWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	const bad = "[server]\nport = [\n"
	if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "config.toml:") {
		t.Fatalf("expected a parse location, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != bad {
		t.Fatal("original config changed", err)
	}
}

func TestModelSourcesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Models.Sources.PixAI != "" || c.Models.Sources.AnimeTIMM != "" {
		t.Fatal("user-provided repositories must start blank")
	}
	const root = "https://example.org/models/resolve/test-revision"
	c.Models.Sources.AnimeTIMM = root
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(dir)
	if err != nil || reloaded.Models.Sources.ByID()["animetimm-convformer-s36"] != root {
		t.Fatalf("reloaded sources: %+v, %v", reloaded.Models.Sources, err)
	}
}
