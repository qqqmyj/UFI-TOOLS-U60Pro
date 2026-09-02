package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	defaultFactoryResetDataDir    = "/data/ufi-tools"
	defaultFactoryResetPluginsDir = "/data/plugins"
)

var factoryResetPreservedFiles = map[string]struct{}{
	"service.sh":       {},
	"ufi-tools-u60pro": {},
}

// cleanupAfterConfirmedFactoryReset removes all application state only after a
// confirmed factory-reset detection. On the device the destructive target is
// deliberately fixed, so a corrupted data_dir setting cannot widen the scope.
func cleanupAfterConfirmedFactoryReset(dataDir string) error {
	dataDir = filepath.Clean(dataDir)
	pluginsDir := defaultFactoryResetPluginsDir
	if runtime.GOOS == "linux" {
		if dataDir != defaultFactoryResetDataDir {
			return fmt.Errorf("refuse factory reset cleanup outside %s: %s", defaultFactoryResetDataDir, dataDir)
		}
	} else {
		// Local development must never touch the host's /data directory.
		pluginsDir = filepath.Join(filepath.Dir(dataDir), "plugins")
	}

	sdcardDetached, detachErr := detachFactoryResetSDCard()
	cleanupErr := cleanupFactoryResetPaths(dataDir, pluginsDir)
	restoreErr := restoreFactoryResetSDCard(dataDir, sdcardDetached)
	logErr := reopenFactoryResetLog(dataDir)
	return errors.Join(detachErr, cleanupErr, restoreErr, logErr)
}

func cleanupFactoryResetPaths(dataDir, pluginsDir string) error {
	dataDir = filepath.Clean(dataDir)
	pluginsDir = filepath.Clean(pluginsDir)
	if err := validateFactoryResetCleanupPath("data", dataDir); err != nil {
		return err
	}
	if err := validateFactoryResetCleanupPath("plugins", pluginsDir); err != nil {
		return err
	}
	if dataDir == pluginsDir {
		return errors.New("factory reset data and plugins directories must differ")
	}

	if info, err := os.Lstat(dataDir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refuse factory reset cleanup through data directory symlink: %s", dataDir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect factory reset data dir: %w", err)
	}

	var errs []error
	if err := os.RemoveAll(pluginsDir); err != nil {
		errs = append(errs, fmt.Errorf("remove plugins dir %s: %w", pluginsDir, err))
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		errs = append(errs, fmt.Errorf("create data dir %s: %w", dataDir, err))
		return errors.Join(errs...)
	}

	entries, err := os.ReadDir(dataDir)
	if err != nil {
		errs = append(errs, fmt.Errorf("read data dir %s: %w", dataDir, err))
		return errors.Join(errs...)
	}
	for _, entry := range entries {
		if _, keep := factoryResetPreservedFiles[entry.Name()]; keep {
			info, infoErr := entry.Info()
			if infoErr == nil && info.Mode().IsRegular() {
				continue
			}
		}
		path := filepath.Join(dataDir, entry.Name())
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, fmt.Errorf("remove factory reset data %s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}

func validateFactoryResetCleanupPath(name, path string) error {
	if path == "" || path == "." || !filepath.IsAbs(path) {
		return fmt.Errorf("refuse unsafe factory reset %s path: %q", name, path)
	}
	if filepath.Dir(path) == path {
		return fmt.Errorf("refuse factory reset cleanup of filesystem root: %s", path)
	}
	return nil
}
