package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	factoryResetStateVersion = 1

	factoryResetStageHandshake = "handshake_started"
	factoryResetStageFlag      = "firmware_flag_observed"

	factoryResetConfidenceConfirmed = "confirmed"
	factoryResetConfidenceSuspected = "suspected"

	defaultEtcResetSentinel     = "/etc/.ufi-tools-factory-reset-sentinel"
	defaultOverlayResetSentinel = "/overlay/.ufi-tools-factory-reset-sentinel"
)

type factoryResetTracker struct {
	mu sync.Mutex

	stateDir        string
	etcSentinel     string
	overlaySentinel string
	readBootID      func() string
	readBootSlot    func() string
	now             func() time.Time
}

type factoryResetMetadata struct {
	Version    int    `json:"version"`
	InstallID  string `json:"install_id"`
	LastBootID string `json:"last_boot_id,omitempty"`
	BootSlot   string `json:"boot_slot,omitempty"`
	UpdatedAt  string `json:"updated_at"`
}

type factoryResetPending struct {
	Version        int      `json:"version"`
	InstallID      string   `json:"install_id"`
	BootID         string   `json:"boot_id,omitempty"`
	BootSlot       string   `json:"boot_slot,omitempty"`
	Stage          string   `json:"stage"`
	PendingModules []string `json:"pending_modules,omitempty"`
	FirmwareFlag   string   `json:"firmware_flag,omitempty"`
	StartedAt      string   `json:"started_at"`
	UpdatedAt      string   `json:"updated_at"`
}

type factoryResetDetection struct {
	Version          int      `json:"version"`
	Confidence       string   `json:"confidence"`
	Reason           string   `json:"reason"`
	DetectedAt       string   `json:"detected_at"`
	PreviousBootID   string   `json:"previous_boot_id,omitempty"`
	CurrentBootID    string   `json:"current_boot_id,omitempty"`
	PreviousBootSlot string   `json:"previous_boot_slot,omitempty"`
	CurrentBootSlot  string   `json:"current_boot_slot,omitempty"`
	PendingStage     string   `json:"pending_stage,omitempty"`
	FirmwareFlag     string   `json:"firmware_flag,omitempty"`
	MissingSentinels []string `json:"missing_sentinels,omitempty"`
}

func newFactoryResetTracker(dataDir string) *factoryResetTracker {
	stateDir := filepath.Join(dataDir, "state", "factory-reset")
	etcSentinel := defaultEtcResetSentinel
	overlaySentinel := defaultOverlayResetSentinel
	if runtime.GOOS != "linux" {
		etcSentinel = filepath.Join(stateDir, "development-etc-sentinel")
		overlaySentinel = filepath.Join(stateDir, "development-overlay-sentinel")
	}
	return &factoryResetTracker{
		stateDir:        stateDir,
		etcSentinel:     etcSentinel,
		overlaySentinel: overlaySentinel,
		readBootID:      currentBootID,
		readBootSlot:    currentBootSlot,
		now:             time.Now,
	}
}

func (t *factoryResetTracker) installIDPath() string {
	return filepath.Join(t.stateDir, "install-id")
}

func (t *factoryResetTracker) metadataPath() string {
	return filepath.Join(t.stateDir, "metadata.json")
}

func (t *factoryResetTracker) pendingPath() string {
	return filepath.Join(t.stateDir, "pending.json")
}

func (t *factoryResetTracker) lastDetectionPath() string {
	return filepath.Join(t.stateDir, "last-detection.json")
}

// Startup checks the state left by the previous boot and then plants fresh
// sentinels. A missing sentinel alone is intentionally only "suspected";
// firmware reset progress plus a reboot promotes the result to "confirmed".
func (t *factoryResetTracker) Startup() (*factoryResetDetection, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := os.MkdirAll(t.stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create factory reset state dir: %w", err)
	}

	installID, created, err := t.loadOrCreateInstallID()
	if err != nil {
		return nil, err
	}

	bootID := strings.TrimSpace(t.readBootID())
	bootSlot := normalizeBootSlot(t.readBootSlot())
	now := t.now().UTC().Format(time.RFC3339Nano)

	var meta factoryResetMetadata
	metaErr := readJSON(t.metadataPath(), &meta)
	baseline := created || errors.Is(metaErr, os.ErrNotExist) || meta.InstallID != installID
	if metaErr != nil && !errors.Is(metaErr, os.ErrNotExist) {
		baseline = true
	}

	if baseline {
		// A missing/corrupt metadata file means this installation has no trusted
		// comparison baseline yet. Discard any orphaned pending record as well.
		_ = os.Remove(t.pendingPath())
		meta = factoryResetMetadata{
			Version:    factoryResetStateVersion,
			InstallID:  installID,
			LastBootID: bootID,
			BootSlot:   bootSlot,
			UpdatedAt:  now,
		}
		var errs []error
		if err := t.plantSentinels(installID); err != nil {
			errs = append(errs, err)
		}
		if err := writeJSONAtomic(t.metadataPath(), &meta, 0o600); err != nil {
			errs = append(errs, fmt.Errorf("write factory reset metadata: %w", err))
		}
		return nil, errors.Join(errs...)
	}

	missing := t.missingSentinels(installID)
	missingEtc := containsString(missing, "etc")
	missingOverlay := containsString(missing, "overlay")
	bootChanged := meta.LastBootID != "" && bootID != "" && meta.LastBootID != bootID
	slotChanged := meta.BootSlot != "" && bootSlot != "" && meta.BootSlot != bootSlot

	var pending factoryResetPending
	pendingErr := readJSON(t.pendingPath(), &pending)
	hasPending := pendingErr == nil && pending.InstallID == installID
	if pendingErr != nil && !errors.Is(pendingErr, os.ErrNotExist) {
		hasPending = false
	}
	if pendingErr == nil && pending.InstallID != installID {
		hasPending = false
		_ = os.Remove(t.pendingPath())
	}

	var detection *factoryResetDetection
	if hasPending && bootChanged {
		confidence := factoryResetConfidenceSuspected
		reason := "reset_handshake_followed_by_reboot"
		if pending.Stage == factoryResetStageFlag {
			confidence = factoryResetConfidenceConfirmed
			reason = "firmware_reset_flag_followed_by_reboot"
		} else if len(missing) > 0 {
			confidence = factoryResetConfidenceConfirmed
			reason = "reset_handshake_reboot_and_missing_sentinel"
		}
		detection = newFactoryResetDetection(confidence, reason, now, meta, bootID, bootSlot, missing, &pending)
		_ = os.Remove(t.pendingPath())
	} else if len(missing) > 0 {
		// A/B OTA changes /etc's upperdir. If only the /etc sentinel is absent and
		// the slot changed, replant it without reporting a factory reset.
		if !(slotChanged && missingEtc && !missingOverlay) {
			reason := "reset_partition_sentinel_missing"
			switch {
			case missingOverlay && missingEtc:
				reason = "both_reset_partition_sentinels_missing"
			case missingOverlay:
				reason = "openwrt_overlay_sentinel_missing"
			case missingEtc:
				reason = "zte_config_sentinel_missing"
			}
			detection = newFactoryResetDetection(factoryResetConfidenceSuspected, reason, now, meta, bootID, bootSlot, missing, nil)
		}
	}

	meta.Version = factoryResetStateVersion
	meta.InstallID = installID
	meta.LastBootID = bootID
	meta.BootSlot = bootSlot
	meta.UpdatedAt = now

	var errs []error
	if detection != nil {
		if err := writeJSONAtomic(t.lastDetectionPath(), detection, 0o600); err != nil {
			errs = append(errs, fmt.Errorf("write factory reset detection: %w", err))
		}
	}
	if err := t.plantSentinels(installID); err != nil {
		errs = append(errs, err)
	}
	if err := writeJSONAtomic(t.metadataPath(), &meta, 0o600); err != nil {
		errs = append(errs, fmt.Errorf("write factory reset metadata: %w", err))
	}
	return detection, errors.Join(errs...)
}

func newFactoryResetDetection(confidence, reason, now string, meta factoryResetMetadata, bootID, bootSlot string, missing []string, pending *factoryResetPending) *factoryResetDetection {
	d := &factoryResetDetection{
		Version:          factoryResetStateVersion,
		Confidence:       confidence,
		Reason:           reason,
		DetectedAt:       now,
		PreviousBootID:   meta.LastBootID,
		CurrentBootID:    bootID,
		PreviousBootSlot: meta.BootSlot,
		CurrentBootSlot:  bootSlot,
		MissingSentinels: append([]string(nil), missing...),
	}
	if pending != nil {
		d.PendingStage = pending.Stage
		d.FirmwareFlag = pending.FirmwareFlag
	}
	return d
}

func (t *factoryResetTracker) MarkHandshakeStarted(modules []string) error {
	return t.updatePending(factoryResetStageHandshake, "", modules)
}

func (t *factoryResetTracker) MarkFirmwareFlag(flag string) error {
	return t.updatePending(factoryResetStageFlag, flag, nil)
}

func (t *factoryResetTracker) updatePending(stage, flag string, modules []string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := os.MkdirAll(t.stateDir, 0o700); err != nil {
		return fmt.Errorf("create factory reset state dir: %w", err)
	}
	installID, _, err := t.loadOrCreateInstallID()
	if err != nil {
		return err
	}

	bootID := strings.TrimSpace(t.readBootID())
	bootSlot := normalizeBootSlot(t.readBootSlot())
	now := t.now().UTC().Format(time.RFC3339Nano)
	var pending factoryResetPending
	if err := readJSON(t.pendingPath(), &pending); err != nil || pending.InstallID != installID || pending.BootID != bootID {
		pending = factoryResetPending{
			Version:   factoryResetStateVersion,
			InstallID: installID,
			BootID:    bootID,
			BootSlot:  bootSlot,
			StartedAt: now,
		}
	}
	// Once a firmware flag was observed, never downgrade the record back to a
	// handshake-only state if the daemon is briefly restarted before reboot.
	if pending.Stage != factoryResetStageFlag || stage == factoryResetStageFlag {
		pending.Stage = stage
	}
	pending.UpdatedAt = now
	if len(modules) > 0 {
		pending.PendingModules = append([]string(nil), modules...)
	}
	if flag != "" {
		pending.FirmwareFlag = flag
	}
	return writeJSONAtomic(t.pendingPath(), &pending, 0o600)
}

func (t *factoryResetTracker) loadOrCreateInstallID() (string, bool, error) {
	path := t.installIDPath()
	data, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(data))
		if id == "" {
			return "", false, errors.New("factory reset install-id is empty")
		}
		return id, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("read factory reset install-id: %w", err)
	}

	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", false, fmt.Errorf("generate factory reset install-id: %w", err)
	}
	id := hex.EncodeToString(random)
	if err := writeFileAtomic(path, []byte(id+"\n"), 0o600); err != nil {
		return "", false, fmt.Errorf("write factory reset install-id: %w", err)
	}
	return id, true, nil
}

func (t *factoryResetTracker) missingSentinels(installID string) []string {
	var missing []string
	if !sentinelMatches(t.etcSentinel, installID) {
		missing = append(missing, "etc")
	}
	if !sentinelMatches(t.overlaySentinel, installID) {
		missing = append(missing, "overlay")
	}
	return missing
}

func (t *factoryResetTracker) plantSentinels(installID string) error {
	var errs []error
	for name, path := range map[string]string{
		"etc":     t.etcSentinel,
		"overlay": t.overlaySentinel,
	} {
		if err := writeFileAtomic(path, []byte(installID+"\n"), 0o600); err != nil {
			errs = append(errs, fmt.Errorf("plant %s factory reset sentinel: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func sentinelMatches(path, installID string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.TrimSpace(string(data)) == strings.TrimSpace(installID)
}

func currentBootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func currentBootSlot() string {
	for _, path := range []string{"/proc/cmdline", "/proc/1/mounts"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, field := range strings.Fields(string(data)) {
			for _, prefix := range []string{"androidboot.slot_suffix=", "androidboot.slot="} {
				if strings.HasPrefix(field, prefix) {
					if slot := normalizeBootSlot(strings.TrimPrefix(field, prefix)); slot != "" {
						return slot
					}
				}
			}
			if slot := normalizeBootSlot(field); slot != "" {
				return slot
			}
		}
	}
	return ""
}

func normalizeBootSlot(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	v = strings.Trim(v, "\"'")
	switch {
	case v == "a" || v == "_a":
		return "_a"
	case v == "b" || v == "_b":
		return "_b"
	case strings.Contains(v, "system_a") || strings.Contains(v, "etc-upper_a") || strings.Contains(v, ".etc-work_a"):
		return "_a"
	case strings.Contains(v, "system_b") || strings.Contains(v, "etc-upper_b") || strings.Contains(v, ".etc-work_b"):
		return "_b"
	default:
		return ""
	}
}

func readJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func writeJSONAtomic(path string, value any, mode os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, mode)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ufi-tools-reset-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		dir, err := os.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		syncErr := dir.Sync()
		closeErr := dir.Close()
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
