package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestFactoryResetTracker(t *testing.T, bootID, slot *string) *factoryResetTracker {
	t.Helper()
	root := t.TempDir()
	tracker := newFactoryResetTracker(root)
	tracker.etcSentinel = filepath.Join(root, "reset-domain", "etc-sentinel")
	tracker.overlaySentinel = filepath.Join(root, "reset-domain", "overlay-sentinel")
	tracker.readBootID = func() string { return *bootID }
	tracker.readBootSlot = func() string { return *slot }
	tracker.now = func() time.Time { return time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC) }
	return tracker
}

func TestFactoryResetTrackerFirstStartupPlantsBaseline(t *testing.T) {
	bootID, slot := "boot-1", "_b"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)

	detection, err := tracker.Startup()
	if err != nil {
		t.Fatalf("Startup() error = %v", err)
	}
	if detection != nil {
		t.Fatalf("Startup() detection = %#v, want nil", detection)
	}
	installID, err := os.ReadFile(tracker.installIDPath())
	if err != nil {
		t.Fatalf("read install id: %v", err)
	}
	if !sentinelMatches(tracker.etcSentinel, string(installID)) {
		t.Fatal("etc sentinel was not planted")
	}
	if !sentinelMatches(tracker.overlaySentinel, string(installID)) {
		t.Fatal("overlay sentinel was not planted")
	}
}

func TestFactoryResetTrackerConfirmsFirmwareFlagAfterReboot(t *testing.T) {
	bootID, slot := "boot-1", "_b"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)
	if _, err := tracker.Startup(); err != nil {
		t.Fatalf("first Startup() error = %v", err)
	}
	if err := tracker.MarkHandshakeStarted([]string{"zte_router", "zte_topsw_led"}); err != nil {
		t.Fatalf("MarkHandshakeStarted() error = %v", err)
	}
	if err := tracker.MarkFirmwareFlag("/tmp/factory_reset_flag"); err != nil {
		t.Fatalf("MarkFirmwareFlag() error = %v", err)
	}

	bootID = "boot-2"
	detection, err := tracker.Startup()
	if err != nil {
		t.Fatalf("second Startup() error = %v", err)
	}
	if detection == nil {
		t.Fatal("second Startup() detection = nil, want confirmed detection")
	}
	if detection.Confidence != factoryResetConfidenceConfirmed {
		t.Fatalf("confidence = %q, want %q", detection.Confidence, factoryResetConfidenceConfirmed)
	}
	if detection.Reason != "firmware_reset_flag_followed_by_reboot" {
		t.Fatalf("reason = %q", detection.Reason)
	}
	if _, err := os.Stat(tracker.pendingPath()); !os.IsNotExist(err) {
		t.Fatalf("pending file still exists, stat error = %v", err)
	}
	if _, err := os.Stat(tracker.lastDetectionPath()); err != nil {
		t.Fatalf("last detection was not persisted: %v", err)
	}
}

func TestFactoryResetTrackerReportsMissingEtcSentinel(t *testing.T) {
	bootID, slot := "boot-1", "_b"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)
	if _, err := tracker.Startup(); err != nil {
		t.Fatalf("first Startup() error = %v", err)
	}
	if err := os.Remove(tracker.etcSentinel); err != nil {
		t.Fatalf("remove etc sentinel: %v", err)
	}

	bootID = "boot-2"
	detection, err := tracker.Startup()
	if err != nil {
		t.Fatalf("second Startup() error = %v", err)
	}
	if detection == nil || detection.Confidence != factoryResetConfidenceSuspected {
		t.Fatalf("detection = %#v, want suspected", detection)
	}
	if detection.Reason != "zte_config_sentinel_missing" {
		t.Fatalf("reason = %q", detection.Reason)
	}
	if !sentinelMatches(tracker.etcSentinel, mustReadInstallID(t, tracker)) {
		t.Fatal("missing etc sentinel was not replanted")
	}
}

func TestFactoryResetTrackerDoesNotTreatSlotSwitchAsReset(t *testing.T) {
	bootID, slot := "boot-1", "_a"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)
	if _, err := tracker.Startup(); err != nil {
		t.Fatalf("first Startup() error = %v", err)
	}
	if err := os.Remove(tracker.etcSentinel); err != nil {
		t.Fatalf("remove etc sentinel: %v", err)
	}

	bootID, slot = "boot-2", "_b"
	detection, err := tracker.Startup()
	if err != nil {
		t.Fatalf("second Startup() error = %v", err)
	}
	if detection != nil {
		t.Fatalf("slot switch detection = %#v, want nil", detection)
	}
	if !sentinelMatches(tracker.etcSentinel, mustReadInstallID(t, tracker)) {
		t.Fatal("slot-switch etc sentinel was not replanted")
	}
}

func TestFactoryResetTrackerReportsPhysicalOverlaySentinelLoss(t *testing.T) {
	bootID, slot := "boot-1", "_b"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)
	if _, err := tracker.Startup(); err != nil {
		t.Fatalf("first Startup() error = %v", err)
	}
	if err := os.Remove(tracker.overlaySentinel); err != nil {
		t.Fatalf("remove overlay sentinel: %v", err)
	}

	bootID = "boot-2"
	detection, err := tracker.Startup()
	if err != nil {
		t.Fatalf("second Startup() error = %v", err)
	}
	if detection == nil || detection.Reason != "openwrt_overlay_sentinel_missing" {
		t.Fatalf("detection = %#v, want overlay sentinel detection", detection)
	}
}

func TestFactoryResetTrackerOrdinaryRebootIsNotReset(t *testing.T) {
	bootID, slot := "boot-1", "_b"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)
	if _, err := tracker.Startup(); err != nil {
		t.Fatalf("first Startup() error = %v", err)
	}

	bootID = "boot-2"
	detection, err := tracker.Startup()
	if err != nil {
		t.Fatalf("second Startup() error = %v", err)
	}
	if detection != nil {
		t.Fatalf("ordinary reboot detection = %#v, want nil", detection)
	}
}

func TestNormalizeBootSlot(t *testing.T) {
	tests := map[string]string{
		"_a":                                     "_a",
		"b":                                      "_b",
		"/dev/block/bootdevice/by-name/system_b": "_b",
		"upperdir=/zteoverlay/etc-upper_a,workdir=/work_a": "_a",
		"unrelated": "",
	}
	for input, want := range tests {
		if got := normalizeBootSlot(input); got != want {
			t.Errorf("normalizeBootSlot(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFactoryResetPendingFlagStageDoesNotDowngrade(t *testing.T) {
	bootID, slot := "boot-1", "_b"
	tracker := newTestFactoryResetTracker(t, &bootID, &slot)
	if _, err := tracker.Startup(); err != nil {
		t.Fatalf("Startup() error = %v", err)
	}
	if err := tracker.MarkFirmwareFlag("/etc_rw/reset_success_flag"); err != nil {
		t.Fatalf("MarkFirmwareFlag() error = %v", err)
	}
	if err := tracker.MarkHandshakeStarted([]string{"zte_router"}); err != nil {
		t.Fatalf("MarkHandshakeStarted() error = %v", err)
	}

	var pending factoryResetPending
	if err := readJSON(tracker.pendingPath(), &pending); err != nil {
		t.Fatalf("read pending: %v", err)
	}
	if pending.Stage != factoryResetStageFlag {
		t.Fatalf("pending stage = %q, want %q", pending.Stage, factoryResetStageFlag)
	}
}

func mustReadInstallID(t *testing.T, tracker *factoryResetTracker) string {
	t.Helper()
	data, err := os.ReadFile(tracker.installIDPath())
	if err != nil {
		t.Fatalf("read install id: %v", err)
	}
	return string(data)
}
