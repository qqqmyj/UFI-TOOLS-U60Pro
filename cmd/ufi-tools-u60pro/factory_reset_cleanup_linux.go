//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func detachFactoryResetSDCard() (bool, error) {
	if os.Getenv(nsReadyEnv) != "1" {
		return false, nil
	}
	if err := syscall.Unmount("/sdcard", syscall.MNT_DETACH); err != nil {
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
			return false, nil
		}
		return false, fmt.Errorf("detach private /sdcard before factory reset cleanup: %w", err)
	}
	return true, nil
}

func restoreFactoryResetSDCard(dataDir string, detached bool) error {
	if !detached {
		return nil
	}
	backend := filepath.Join(dataDir, "sdcard")
	if err := os.MkdirAll(backend, 0o755); err != nil {
		return fmt.Errorf("recreate private sdcard backend: %w", err)
	}
	if err := syscall.Mount(backend, "/sdcard", "", syscall.MS_BIND, ""); err != nil {
		return fmt.Errorf("restore private /sdcard after factory reset cleanup: %w", err)
	}
	return nil
}

// service.sh normally redirects stdout/stderr to this file. Removing the file
// leaves those descriptors attached to an unlinked inode, so reopen only the
// descriptors that were already pointing at the daemon log.
func reopenFactoryResetLog(dataDir string) error {
	expected := filepath.Clean(filepath.Join(dataDir, "ufi-tools-u60pro.log"))
	var reopenFDs []int
	for _, fd := range []int{int(os.Stdout.Fd()), int(os.Stderr.Fd())} {
		target, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
		if err != nil {
			continue
		}
		target = strings.TrimSuffix(target, " (deleted)")
		if filepath.Clean(target) == expected {
			reopenFDs = append(reopenFDs, fd)
		}
	}
	if len(reopenFDs) == 0 {
		return nil
	}

	f, err := os.OpenFile(expected, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("reopen daemon log after factory reset cleanup: %w", err)
	}
	defer f.Close()
	for _, fd := range reopenFDs {
		if err := unix.Dup3(int(f.Fd()), fd, 0); err != nil {
			return fmt.Errorf("redirect fd %d to regenerated daemon log: %w", fd, err)
		}
	}
	return nil
}
