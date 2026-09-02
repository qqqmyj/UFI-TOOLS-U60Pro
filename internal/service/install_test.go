package service

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestInstallCreatesEmbeddedScript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin", "service.sh")
	t.Setenv(pathEnv, path)

	result, err := Install()
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if result.Path != path || !result.Updated {
		t.Fatalf("Install() result = %+v, want path %q updated", result, path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !bytes.Equal(got, script) {
		t.Fatal("installed service.sh does not match embedded content")
	}
	assertExecutableMode(t, path)
}

func TestInstallReplacesStaleContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pathEnv, path)

	result, err := Install()
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if !result.Updated {
		t.Fatal("Install() did not report replacing stale content")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, script) {
		t.Fatal("stale service.sh was not replaced")
	}
	assertExecutableMode(t, path)
}

func TestInstallIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.sh")
	t.Setenv(pathEnv, path)
	if _, err := Install(); err != nil {
		t.Fatal(err)
	}
	wantTime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, wantTime, wantTime); err != nil {
		t.Fatal(err)
	}

	result, err := Install()
	if err != nil {
		t.Fatalf("second Install() error = %v", err)
	}
	if result.Updated {
		t.Fatal("second Install() unexpectedly rewrote identical content")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(wantTime) {
		t.Fatalf("modification time = %v, want %v", info.ModTime(), wantTime)
	}
}

func TestInstallRepairsModeWithoutRewriting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX executable mode bits")
	}
	path := filepath.Join(t.TempDir(), "service.sh")
	if err := os.WriteFile(path, script, 0o600); err != nil {
		t.Fatal(err)
	}
	wantTime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, wantTime, wantTime); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pathEnv, path)

	result, err := Install()
	if err != nil {
		t.Fatal(err)
	}
	if result.Updated {
		t.Fatal("mode-only repair unexpectedly rewrote the script")
	}
	assertExecutableMode(t, path)
}

func TestInstallRemovesPersistentLegacyPID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "service.sh")
	legacyPID := filepath.Join(dir, legacyPIDName)
	if err := os.WriteFile(legacyPID, []byte("13485\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pathEnv, path)

	result, err := Install()
	if err != nil {
		t.Fatal(err)
	}
	if !result.LegacyPIDRemoved {
		t.Fatal("Install() did not report removing the persistent legacy PID")
	}
	if _, err := os.Stat(legacyPID); !os.IsNotExist(err) {
		t.Fatalf("legacy PID still exists, stat error = %v", err)
	}
}

func assertExecutableMode(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("mode = %o, want 755", got)
	}
}
