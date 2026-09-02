//go:build !windows

package service

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestScriptRejectsStalePIDAndDoesNotKillUnrelatedProcess(t *testing.T) {
	sh := testShell(t)
	yes := testYes(t)
	dir := t.TempDir()
	ext := filepath.Ext(yes)
	ufiBinary := filepath.Join(dir, "ufi-tools-u60pro"+ext)
	unrelatedBinary := filepath.Join(dir, "unrelated"+ext)
	copyExecutable(t, yes, ufiBinary)
	copyExecutable(t, yes, unrelatedBinary)

	pidFile := filepath.Join(dir, "runtime.pid")
	legacyPID := filepath.Join(dir, legacyPIDName)
	scriptPath := filepath.Join(dir, "service.sh")
	if err := os.WriteFile(scriptPath, script, 0o755); err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(),
		"PATH=/usr/bin:/bin",
		"UFI_TOOLS_MODULE_DIR="+shellPath(dir),
		"UFI_TOOLS_BIN_PATH="+shellPath(ufiBinary),
		"UFI_TOOLS_PID_FILE="+shellPath(pidFile),
		"UFI_TOOLS_LEGACY_PID_FILE="+shellPath(legacyPID),
		"UFI_TOOLS_LOG_FILE=/dev/null",
		"TEST_UNRELATED_BIN="+shellPath(unrelatedBinary),
		"TEST_PID_FILE="+shellPath(pidFile),
		"TEST_LEGACY_PID_FILE="+shellPath(legacyPID),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	launch := exec.CommandContext(ctx, sh, "-c", `nohup "$TEST_UNRELATED_BIN" >/dev/null 2>&1 & pid=$!; printf '%s\n' "$pid" > "$TEST_PID_FILE"; printf '%s\n' "$pid" > "$TEST_LEGACY_PID_FILE"`)
	launch.Env = env
	if out, err := launch.CombinedOutput(); err != nil {
		t.Fatalf("start unrelated process: %v\n%s", err, out)
	}
	unrelatedPID := readPID(t, pidFile)
	t.Cleanup(func() { killMatchingPID(sh, env, unrelatedPID, unrelatedBinary) })
	assertPIDRunning(t, sh, env, unrelatedPID)

	out := runScript(t, sh, scriptPath, env, "start")
	if !strings.Contains(out, "已启动") {
		t.Fatalf("start output = %q, want successful start", out)
	}
	assertPIDRunning(t, sh, env, unrelatedPID)
	if _, err := os.Stat(legacyPID); !os.IsNotExist(err) {
		t.Fatalf("legacy PID still exists, stat error = %v", err)
	}

	activePID := readPID(t, pidFile)
	if activePID == unrelatedPID {
		t.Fatalf("stale unrelated PID %d was accepted as UFI-TOOLS", activePID)
	}
	t.Cleanup(func() { killMatchingPID(sh, env, activePID, ufiBinary) })
	assertPIDRunning(t, sh, env, activePID)

	runScript(t, sh, scriptPath, env, "stop")
	assertPIDRunning(t, sh, env, unrelatedPID)
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("runtime PID still exists after stop, stat error = %v", err)
	}
}

func testShell(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat("/proc"); err != nil {
		t.Skip("service script process checks require /proc")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is unavailable")
	}
	return sh
}

func testYes(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("yes")
	if err != nil {
		t.Skip("yes is unavailable")
	}
	return path
}

func runScript(t *testing.T, sh, scriptPath string, env []string, action string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, scriptPath, action)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("service.sh %s timed out: %s", action, out)
	}
	if err != nil {
		t.Fatalf("service.sh %s: %v\n%s", action, err, out)
	}
	return string(out)
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read PID %s: %v", path, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("parse PID %q: %v", b, err)
	}
	return pid
}

func assertPIDRunning(t *testing.T, sh string, env []string, pid int) {
	t.Helper()
	cmd := exec.Command(sh, "-c", `kill -0 "$TEST_CHECK_PID"`)
	cmd.Env = append(env, "TEST_CHECK_PID="+strconv.Itoa(pid))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PID %d is not running: %v\n%s", pid, err, out)
	}
}

func killMatchingPID(sh string, env []string, pid int, expectedPath string) {
	cmd := exec.Command(sh, "-c", `actual=$(readlink "/proc/$TEST_CHECK_PID/exe" 2>/dev/null); actual="${actual% (deleted)}"; expected=$(readlink -f "$TEST_EXPECTED_BIN" 2>/dev/null); if [ -n "$actual" ] && [ "$actual" = "$expected" ]; then kill -KILL "$TEST_CHECK_PID" 2>/dev/null || true; fi`)
	cmd.Env = append(env,
		"TEST_CHECK_PID="+strconv.Itoa(pid),
		"TEST_EXPECTED_BIN="+expectedPath,
	)
	_ = cmd.Run()
}

func shellPath(path string) string {
	return filepath.ToSlash(path)
}

func copyExecutable(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		t.Fatal(err)
	}
}
