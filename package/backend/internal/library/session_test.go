package library

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestDirectoryLockAcrossProcesses(t *testing.T) {
	if dir := os.Getenv("PRISM_LOCK_TEST_CHILD"); dir != "" {
		_, err := Open(t.Context(), dir, 1)
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("expected a locked library: %v", err)
		}
		return
	}
	dir := t.TempDir()
	s, err := Open(t.Context(), dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDirectoryLockAcrossProcesses$")
	cmd.Env = append(os.Environ(), "PRISM_LOCK_TEST_CHILD="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lock probe: %v\n%s", err, out)
	}
}

func TestLayoutGateAndVersions(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	old := s.GroupVersion("group")
	s.Changed("group")
	if s.GroupVersion("group") <= old || s.Version() != s.GroupVersion("group") || s.GroupVersion("other") != old {
		t.Fatal("invalid group revision")
	}
	if _, err := ValidatePath(filepath.Join(dir, "library", "groups", "nested")); err == nil {
		t.Fatal("accepted nested gallery")
	}
	release, err := s.Shared(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err = s.Close(deadline)
	release()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close bypassed an active reader: %v", err)
	}
	tmp := filepath.Join(dir, "temp", "upload")
	if err := os.WriteFile(tmp, []byte("partial upload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Shared(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal("stale session accepted new reader")
	}
	again, err := Open(ctx, dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close(context.Background())
	if again.New || again.GroupVersion("group") <= s.Version() {
		t.Fatal("revision reused across sessions")
	}
	if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp was not cleaned: %v", err)
	}
}

func TestRefusesUnownedTemp(t *testing.T) {
	dir := t.TempDir()
	temp := filepath.Join(dir, "temp")
	if err := os.Mkdir(temp, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(temp, "personal")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), dir, 1); err == nil {
		t.Fatal("accepted unowned directory")
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "keep" {
		t.Fatal("deleted existing file")
	}
}

func TestLinkedDatabaseAndWALAreRejected(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	first, err := Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "prism.db")
	if err := os.Link(filepath.Join(dir, "prism.db"), alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	if _, err := Open(ctx, filepath.Dir(alias), 1); err == nil {
		t.Fatal("hard-linked database opened under a second directory lock")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(outside, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, "prism.db-wal")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, dir, 1); err == nil {
		t.Fatal("opened linked WAL")
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "untouched" {
		t.Fatalf("linked file changed: %v", err)
	}
}

func TestTempDirectoryLinkIsRejected(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	first, err := Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(dir, "temp")
	if err := os.Remove(temp); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	name := filepath.Join(outside, "keep")
	if err := os.WriteFile(name, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, temp); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("directory symlinks unavailable: %v", err)
		}
		// Creating a directory junction on NTFS requires no symlink privilege.
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"New-Item -ItemType Junction -Path $env:PRISM_TEST_LINK -Value $env:PRISM_TEST_TARGET -ErrorAction Stop | Out-Null")
		cmd.Env = append(os.Environ(), "PRISM_TEST_LINK="+temp, "PRISM_TEST_TARGET="+outside)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Skipf("directory links unavailable: %v, %s", e, out)
		}
	}
	if _, err := Open(ctx, dir, 1); err == nil {
		t.Fatal("opened library with redirected temp")
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatal(err)
	}
}
