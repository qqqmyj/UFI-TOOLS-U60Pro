package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupFactoryResetPathsKeepsOnlyServiceAndBinary(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data", "ufi-tools")
	pluginsDir := filepath.Join(root, "data", "plugins")

	mustWriteTestFile(t, filepath.Join(dataDir, "service.sh"), "service")
	mustWriteTestFile(t, filepath.Join(dataDir, "ufi-tools-u60pro"), "binary")
	mustWriteTestFile(t, filepath.Join(dataDir, "config.json"), "old config")
	mustWriteTestFile(t, filepath.Join(dataDir, "data", "ufi-tools.db"), "old database")
	mustWriteTestFile(t, filepath.Join(dataDir, "state", "factory-reset", "pending.json"), "old state")
	mustWriteTestFile(t, filepath.Join(dataDir, "sdcard", "ufi_tools_boot.sh"), "old plugin boot")
	mustWriteTestFile(t, filepath.Join(pluginsDir, "sample", "plugin.sh"), "old plugin")

	if err := cleanupFactoryResetPaths(dataDir, pluginsDir); err != nil {
		t.Fatalf("cleanupFactoryResetPaths() error = %v", err)
	}

	if _, err := os.Stat(pluginsDir); !os.IsNotExist(err) {
		t.Fatalf("plugins dir still exists, stat error = %v", err)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dataDir, err)
	}
	if len(entries) != 2 || entries[0].Name() != "service.sh" || entries[1].Name() != "ufi-tools-u60pro" {
		t.Fatalf("remaining entries = %v, want service.sh and ufi-tools-u60pro", entryNames(entries))
	}
	assertTestFileContent(t, filepath.Join(dataDir, "service.sh"), "service")
	assertTestFileContent(t, filepath.Join(dataDir, "ufi-tools-u60pro"), "binary")
}

func TestCleanupFactoryResetPathsDoesNotPreserveDirectoryByName(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data", "ufi-tools")
	pluginsDir := filepath.Join(root, "data", "plugins")
	mustWriteTestFile(t, filepath.Join(dataDir, "service.sh", "unexpected"), "data")
	mustWriteTestFile(t, filepath.Join(dataDir, "ufi-tools-u60pro"), "binary")

	if err := cleanupFactoryResetPaths(dataDir, pluginsDir); err != nil {
		t.Fatalf("cleanupFactoryResetPaths() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "service.sh")); !os.IsNotExist(err) {
		t.Fatalf("directory named service.sh was preserved, stat error = %v", err)
	}
	assertTestFileContent(t, filepath.Join(dataDir, "ufi-tools-u60pro"), "binary")
}

func TestCleanupFactoryResetPathsRejectsFilesystemRoot(t *testing.T) {
	root := filepath.Clean(string(os.PathSeparator))
	if err := cleanupFactoryResetPaths(root, filepath.Join(t.TempDir(), "plugins")); err == nil {
		t.Fatal("cleanupFactoryResetPaths() accepted filesystem root")
	}
}

func mustWriteTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

func assertTestFileContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("content of %s = %q, want %q", path, got, want)
	}
}

func entryNames(entries []os.DirEntry) []string {
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}
