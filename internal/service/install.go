// Package service embeds and maintains the device startup script.
package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const pathEnv = "UFI_TOOLS_SERVICE_PATH"

const legacyPIDName = "ufi-tools-u60pro.pid"

//go:embed service.sh
var script []byte

// InstallResult describes the startup script checked by Install.
type InstallResult struct {
	Path             string
	Updated          bool
	LegacyPIDRemoved bool
}

// Install writes the embedded service.sh beside the running binary. Tests and
// custom deployments may override that location with UFI_TOOLS_SERVICE_PATH.
// Existing content is replaced only when it differs; executable permissions
// are repaired on every call.
func Install() (InstallResult, error) {
	path, err := installPath()
	if err != nil {
		return InstallResult{}, err
	}
	updated, err := installAt(path)
	result := InstallResult{Path: path, Updated: updated}
	if err != nil {
		return result, err
	}
	legacyPID := filepath.Join(filepath.Dir(path), legacyPIDName)
	if err := os.Remove(legacyPID); err == nil {
		result.LegacyPIDRemoved = true
	} else if !os.IsNotExist(err) {
		return result, fmt.Errorf("service: remove legacy PID file %s: %w", legacyPID, err)
	}
	return result, nil
}

func installPath() (string, error) {
	if path := os.Getenv(pathEnv); path != "" {
		return filepath.Clean(path), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("service: resolve executable: %w", err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(exe); resolveErr == nil {
		exe = resolved
	}
	return filepath.Join(filepath.Dir(exe), "service.sh"), nil
}

func installAt(path string) (bool, error) {
	if path == "" {
		return false, fmt.Errorf("service: install path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, fmt.Errorf("service: create install dir: %w", err)
	}

	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		existing, readErr := os.ReadFile(path)
		if readErr == nil && bytes.Equal(existing, script) {
			if chmodErr := os.Chmod(path, 0o755); chmodErr != nil {
				return false, fmt.Errorf("service: chmod %s: %w", path, chmodErr)
			}
			return false, nil
		}
	} else if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("service: inspect %s: %w", path, err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".service.sh-*")
	if err != nil {
		return false, fmt.Errorf("service: create temporary script: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(script); err != nil {
		cleanup()
		return false, fmt.Errorf("service: write temporary script: %w", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		cleanup()
		return false, fmt.Errorf("service: chmod temporary script: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return false, fmt.Errorf("service: sync temporary script: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return false, fmt.Errorf("service: close temporary script: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		// Windows cannot rename over an existing file. Production devices use
		// the atomic POSIX path above; this fallback also keeps local tests and
		// development installs working.
		if runtime.GOOS != "windows" {
			_ = os.Remove(tmpPath)
			return false, fmt.Errorf("service: replace %s: %w", path, err)
		}
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			_ = os.Remove(tmpPath)
			return false, fmt.Errorf("service: remove old %s: %w", path, removeErr)
		}
		if retryErr := os.Rename(tmpPath, path); retryErr != nil {
			_ = os.Remove(tmpPath)
			return false, fmt.Errorf("service: replace %s: %w", path, retryErr)
		}
	}
	return true, nil
}
