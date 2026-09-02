package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestWriteJSONSetsContentLength(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusCreated, map[string]any{
		"result": "success",
		"value":  42,
	})

	result := w.Result()
	if result.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want %d", result.StatusCode, http.StatusCreated)
	}
	body := w.Body.Bytes()
	if got, want := result.Header.Get("Content-Length"), strconv.Itoa(len(body)); got != want {
		t.Fatalf("Content-Length = %q, want %q", got, want)
	}
	if got := result.Header.Get("Transfer-Encoding"); got != "" {
		t.Fatalf("Transfer-Encoding = %q, want empty", got)
	}

	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if decoded["result"] != "success" || decoded["value"] != float64(42) {
		t.Fatalf("unexpected JSON: %#v", decoded)
	}
}

func TestWriteJSONAvoidsChunkedForLargeResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"payload": strings.Repeat("x", 3<<10)})
	}))
	defer server.Close()

	resp, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if resp.ContentLength != int64(len(body)) {
		t.Fatalf("ContentLength = %d, want %d", resp.ContentLength, len(body))
	}
	if len(resp.TransferEncoding) != 0 {
		t.Fatalf("TransferEncoding = %v, want none", resp.TransferEncoding)
	}
}

type benchmarkResponseWriter struct {
	header http.Header
}

func (w *benchmarkResponseWriter) Header() http.Header         { return w.header }
func (w *benchmarkResponseWriter) WriteHeader(_ int)           {}
func (w *benchmarkResponseWriter) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkWriteJSON(b *testing.B) {
	payload := map[string]any{
		"cpu_usage": 37.5,
		"cpuFreqInfo": map[string]cpuCoreFrequencyResponse{
			"cpu0": {Cur: 768, Max: 2208},
			"cpu1": {Cur: 1804, Max: 2208},
		},
		"payload": strings.Repeat("x", 2<<10),
	}
	w := &benchmarkResponseWriter{header: make(http.Header)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		writeJSON(w, http.StatusOK, payload)
	}
}
