package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"prism/internal/config"
	"prism/internal/library"
	"prism/internal/tasks"
	"prism/internal/tui"
)

func TestSwitchInheritsPersistsAndRollsBack(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	a := newApp(ctx, home, "test", func() {})
	a.cfg = config.Default(home)
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a.scheduler = tasks.New(2, a.bus, a.logger)
	original := a.cfg.Library.Path
	target := filepath.Join(home, "second")
	if err := a.attach(ctx, original, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := a.closeGallery(context.Background()); err != nil {
			t.Error(err)
		}
	})
	patch := func(body map[string]string) (mergedSettings, error) {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		v, err := a.PatchSettings(ctx, data)
		if err != nil {
			return mergedSettings{}, err
		}
		return v.(mergedSettings), nil
	}
	check := func(body map[string]string, path, language, theme string) {
		t.Helper()
		v, err := patch(body)
		if err != nil {
			t.Fatal(err)
		}
		if !samePath(v.DBPath, path) || v.Language != language || v.Theme == nil || *v.Theme != theme {
			t.Fatalf("unexpected settings: %+v", v)
		}
	}
	check(map[string]string{"language": "zh-CN", "theme": "dark"}, original, "zh-CN", "dark")
	sub := a.bus.Subscribe()
	defer sub.Close()
	sub.Drain()
	check(map[string]string{"dbPath": target}, target, "zh-CN", "dark")
	seen := map[string]bool{}
	for _, e := range sub.Drain() {
		seen[e.Topic] = true
	}
	if !seen["reset"] || !seen["settings"] {
		t.Fatalf("missing settings invalidations: %v", seen)
	}
	check(map[string]string{"language": "en", "theme": "light"}, target, "en", "light")
	check(map[string]string{"dbPath": original}, original, "zh-CN", "dark")
	other, err := library.Open(ctx, target, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = patch(map[string]string{"dbPath": target})
	if !errors.Is(err, library.ErrLocked) {
		t.Fatalf("expected locked gallery: %v", err)
	}
	if err := other.Close(ctx); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{}, original, "zh-CN", "dark")
	check(map[string]string{"dbPath": target}, target, "en", "light")
	if err := a.closeGallery(ctx); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(home)
	if err != nil || !samePath(c.Library.Path, target) {
		t.Fatalf("persisted path: %s, %v", c.Library.Path, err)
	}
	if err := a.attach(ctx, c.Library.Path, nil); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{}, target, "en", "light")
	bad := filepath.Join(home, "invalid-patch")
	if _, err := patch(map[string]string{"dbPath": bad, "language": "bad"}); err == nil {
		t.Fatal("invalid patch accepted")
	}
	if _, err := os.Stat(bad); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid patch touched destination: %v", err)
	}
}

func TestStartupFailureStillAllowsSelectingGallery(t *testing.T) {
	home := t.TempDir()
	a := newApp(t.Context(), home, "test", func() {})
	a.cfg = config.Default(home)
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a.scheduler = tasks.New(1, a.bus, a.logger)
	a.problem(a.cfg.Library.Path, library.ErrLocked)
	if a.Snapshot().Library.Problem.Kind != tui.ProblemLocked {
		t.Fatal("wrong lock diagnosis")
	}
	body, err := json.Marshal(map[string]string{"dbPath": filepath.Join(home, "recovered")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.PatchSettings(t.Context(), body); err != nil {
		t.Fatal(err)
	}
	if a.Snapshot().Library.Problem != nil {
		t.Fatal("gallery still appears unavailable")
	}
	if err = a.closeGallery(t.Context()); err != nil {
		t.Fatal(err)
	}
}
