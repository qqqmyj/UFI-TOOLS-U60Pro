package device

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	dataAMBRLine = "2026-07-19 12:48:18 : [DATA] pdu_session_id=2 msg_type=194 dnn=3gnet session_ambr_dl=1000 session_ambr_dl_unit=6(1Mbps) session_ambr_ul=100 session_ambr_ul_unit=6(1Mbps)"
	imsAMBRLine  = "2026-07-19 12:48:18 : [DATA] pdu_session_id=1 msg_type=194 dnn=IMS session_ambr_dl=30000 session_ambr_dl_unit=1(1Kbps) session_ambr_ul=30000 session_ambr_ul_unit=1(1Kbps)"
)

func TestReadKeyLogMetricsSameTimestamp(t *testing.T) {
	path := writeKeyLog(t, strings.Join([]string{
		imsAMBRLine,
		dataAMBRLine,
		"2026-07-19 12:48:18 : [DATA] qci = 6 6",
	}, "\n"))

	got := readKeyLogMetricsFiles(context.Background(), []string{path})
	if got.QCI != "6" {
		t.Fatalf("QCI = %q, want 6", got.QCI)
	}
	if got.AMBR.DLValue != "1000" || got.AMBR.DLUnit != "6(1Mbps)" ||
		got.AMBR.ULValue != "100" || got.AMBR.ULUnit != "6(1Mbps)" {
		t.Fatalf("AMBR = %#v, want non-IMS data session", got.AMBR)
	}
}

func TestReadKeyLogMetricsFilePriorityAndFallback(t *testing.T) {
	oldPath := writeKeyLog(t, completeRecord("2026-07-18 10:00:00", "5", "200", "20"))
	newPath := writeKeyLog(t, completeRecord("2026-07-19 10:00:00", "6", "1000", "100"))

	got := readKeyLogMetricsFiles(context.Background(), []string{newPath, oldPath})
	if got.QCI != "6" || got.AMBR.DLValue != "1000" {
		t.Fatalf("new file result = %#v", got)
	}

	missing := filepath.Join(t.TempDir(), "missing.log")
	got = readKeyLogMetricsFiles(context.Background(), []string{missing, oldPath})
	if got.QCI != "5" || got.AMBR.DLValue != "200" {
		t.Fatalf("rotated fallback result = %#v", got)
	}
}

func TestReadKeyLogMetricsSkipsIncompleteAndIMSOnlyGroups(t *testing.T) {
	path := writeKeyLog(t, strings.Join([]string{
		completeRecord("2026-07-19 10:00:00", "7", "500", "50"),
		"2026-07-19 11:00:00 : [DATA] pdu_session_id=1 dnn=IMS session_ambr_dl=30000 session_ambr_dl_unit=1(1Kbps) session_ambr_ul=30000 session_ambr_ul_unit=1(1Kbps)",
		"2026-07-19 11:00:00 : [DATA] qci = 9 9",
		"2026-07-19 12:00:00 : [DATA] qci = 8 8",
	}, "\n"))

	got := readKeyLogMetricsFiles(context.Background(), []string{path})
	if got.QCI != "7" || got.AMBR.DLValue != "500" {
		t.Fatalf("result = %#v, want older complete non-IMS group", got)
	}
}

func TestReadKeyLogMetricsAcrossReverseReadChunks(t *testing.T) {
	path := writeKeyLog(t, completeRecord("2026-07-19 10:00:00", "6", "1000", "100")+
		"\n"+strings.Repeat("unrelated modem log line\n", 5000))

	got := readKeyLogMetricsFiles(context.Background(), []string{path})
	if got.QCI != "6" || got.AMBR.DLValue != "1000" {
		t.Fatalf("chunked result = %#v", got)
	}
}

func TestAMBRToMbps(t *testing.T) {
	tests := []struct {
		value string
		unit  string
		want  string
	}{
		{"30000", "1(1Kbps)", "30"},
		{"1000", "6(1Mbps)", "1000"},
		{"100", "6", "100"},
		{"2", "11(1Gbps)", "2000"},
		{"12", "unknown", "12"},
	}
	for _, tt := range tests {
		if got := AMBRToMbps(tt.value, tt.unit); got != tt.want {
			t.Errorf("AMBRToMbps(%q, %q) = %q, want %q", tt.value, tt.unit, got, tt.want)
		}
	}
}

func TestClearKeyLogFiles(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "key.log")
	second := filepath.Join(dir, "key.log.0")
	if err := os.WriteFile(first, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("123"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := clearKeyLogFiles([]string{first, second, filepath.Join(dir, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	if result.Files != 2 || result.Bytes != 8 {
		t.Fatalf("result = %#v, want 2 files and 8 bytes", result)
	}
	for _, path := range []string{first, second} {
		info, statErr := os.Stat(path)
		if statErr != nil || info.Size() != 0 {
			t.Fatalf("%s was not truncated: info=%v err=%v", path, info, statErr)
		}
	}
}

func TestInvalidateKeyLogMetricsDiscardsInFlightResult(t *testing.T) {
	collector := New(nil, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	result := make(chan KeyLogMetrics, 1)

	go func() {
		result <- collector.cachedKeyLogMetrics("keylog_metrics", time.Minute, func() KeyLogMetrics {
			close(started)
			<-release
			return KeyLogMetrics{QCI: "6", AMBR: AMBR{DLValue: "1000", ULValue: "100"}}
		})
	}()
	<-started
	collector.InvalidateKeyLogMetrics()
	close(release)

	if got := <-result; got != (KeyLogMetrics{}) {
		t.Fatalf("in-flight result survived invalidation: %#v", got)
	}
	collector.callCacheMu.RLock()
	_, cached := collector.callCache["keylog_metrics"]
	collector.callCacheMu.RUnlock()
	if cached {
		t.Fatal("invalidated in-flight result was cached")
	}
}

func BenchmarkReadKeyLogMetrics(b *testing.B) {
	path := filepath.Join(b.TempDir(), "key.log")
	content := strings.Repeat("2026-07-19 12:48:17 : unrelated modem event\n", 3000) +
		completeRecord("2026-07-19 12:48:18", "6", "1000", "100")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := readKeyLogMetricsFiles(context.Background(), []string{path}); got.QCI != "6" {
			b.Fatal(got)
		}
	}
}

func completeRecord(timestamp, qci, dl, ul string) string {
	return timestamp + " : [DATA] pdu_session_id=2 dnn=3gnet session_ambr_dl=" + dl +
		" session_ambr_dl_unit=6(1Mbps) session_ambr_ul=" + ul +
		" session_ambr_ul_unit=6(1Mbps)\n" + timestamp + " : [DATA] qci = " + qci + " " + qci
}

func writeKeyLog(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.log")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
