// Package device parses QCI and session AMBR from ZTE modem event logs.
package device

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

const (
	// KeyLogFile is the active modem event log on the device.
	KeyLogFile = "/data/logfs/key.log"
	// KeyLogRotatedFile is the immediately preceding modem event log.
	KeyLogRotatedFile = "/data/logfs/key.log.0"

	keyLogChunkSize = 64 * 1024
)

var (
	keyLogFiles      = []string{KeyLogFile, KeyLogRotatedFile}
	keyLogBufferPool = sync.Pool{New: func() any {
		// The extra capacity normally holds a line split across two chunks.
		return make([]byte, keyLogChunkSize, keyLogChunkSize*2)
	}}
	ambrParenRegex = regexp.MustCompile(`\(\s*([\d.]+)\s*([KkMmGg]?)b?ps?\s*\)`)
)

// AMBR contains the raw values and units from one non-IMS session record.
type AMBR struct {
	DLValue string
	DLUnit  string
	ULValue string
	ULUnit  string
}

func (a AMBR) complete() bool {
	return a.DLValue != "" && a.ULValue != ""
}

// KeyLogMetrics keeps QCI and AMBR from the same timestamp group.
type KeyLogMetrics struct {
	QCI  string
	AMBR AMBR
}

func (m KeyLogMetrics) complete() bool {
	return m.QCI != "" && m.AMBR.complete()
}

// KeyLogClearResult reports how much data was removed from the fixed log files.
type KeyLogClearResult struct {
	Files int
	Bytes int64
}

// ReadKeyLogMetrics returns the newest complete non-IMS QCI/AMBR record. The
// active file is searched before its rotated predecessor.
func ReadKeyLogMetrics(ctx context.Context) KeyLogMetrics {
	if runtime.GOOS != "linux" {
		return KeyLogMetrics{}
	}
	return readKeyLogMetricsFiles(ctx, keyLogFiles)
}

// QCI is retained for callers that only need QCI. Collector uses the combined
// reader so it does not scan the logs twice.
func QCI(ctx context.Context) string {
	return ReadKeyLogMetrics(ctx).QCI
}

// SessionAMBR is retained for callers that only need AMBR.
func SessionAMBR(ctx context.Context) AMBR {
	return ReadKeyLogMetrics(ctx).AMBR
}

type keyLogGroup struct {
	timestamp string
	metrics   KeyLogMetrics
}

func readKeyLogMetricsFiles(ctx context.Context, paths []string) KeyLogMetrics {
	var group keyLogGroup
	consume := func(line []byte) bool {
		if len(line) < 19 || (!containsFoldASCII(line, "qci") &&
			!containsFoldASCII(line, "5qi") && !containsFoldASCII(line, "session_ambr")) {
			return false
		}

		timestamp := line[:19]
		if !validKeyLogTimestamp(timestamp) {
			return false
		}
		stamp := string(timestamp)
		if group.timestamp != "" && group.timestamp != stamp {
			if group.metrics.complete() {
				return true
			}
			group = keyLogGroup{}
		}
		if group.timestamp == "" {
			group.timestamp = stamp
		}

		if group.metrics.QCI == "" {
			group.metrics.QCI = parseQCI(line)
		}
		if !group.metrics.AMBR.complete() && containsFoldASCII(line, "session_ambr") {
			if ambr, ok := parseAMBR(line); ok {
				group.metrics.AMBR = ambr
			}
		}
		return false
	}

	for _, path := range paths {
		stopped, err := scanKeyLogReverse(ctx, path, consume)
		if stopped {
			return group.metrics
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
	}
	if group.metrics.complete() {
		return group.metrics
	}
	return KeyLogMetrics{}
}

// scanKeyLogReverse visits lines newest-first without loading the whole file.
func scanKeyLogReverse(ctx context.Context, path string, visit func([]byte) bool) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	position := info.Size()
	if position == 0 {
		return false, nil
	}

	pooled := keyLogBufferPool.Get().([]byte)
	defer keyLogBufferPool.Put(pooled[:keyLogChunkSize])
	var carry []byte

	for position > 0 {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		default:
		}

		readSize := int64(keyLogChunkSize)
		if position < readSize {
			readSize = position
		}
		start := position - readSize
		buffer := pooled[:int(readSize)]
		n, readErr := f.ReadAt(buffer, start)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return false, readErr
		}
		data := append(buffer[:n], carry...)
		lineEnd := len(data)
		for i := len(data) - 1; i >= 0; i-- {
			if data[i] != '\n' {
				continue
			}
			line := trimKeyLogLine(data[i+1 : lineEnd])
			if len(line) > 0 && visit(line) {
				return true, nil
			}
			lineEnd = i
		}
		carry = append(carry[:0], data[:lineEnd]...)
		position = start
	}

	line := trimKeyLogLine(carry)
	return len(line) > 0 && visit(line), nil
}

func trimKeyLogLine(line []byte) []byte {
	for len(line) > 0 && (line[len(line)-1] == '\r' || line[len(line)-1] == '\n') {
		line = line[:len(line)-1]
	}
	return line
}

func validKeyLogTimestamp(v []byte) bool {
	return len(v) == 19 && v[4] == '-' && v[7] == '-' && v[10] == ' ' &&
		v[13] == ':' && v[16] == ':'
}

func parseQCI(line []byte) string {
	if v := numberAfterToken(line, "qci"); v != "" {
		return v
	}
	return numberAfterToken(line, "5qi")
}

func numberAfterToken(line []byte, token string) string {
	idx := indexFoldASCII(line, token)
	if idx < 0 {
		return ""
	}
	start := idx + len(token)
	for start < len(line) && (line[start] < '0' || line[start] > '9') {
		start++
	}
	end := start
	for end < len(line) && line[end] >= '0' && line[end] <= '9' {
		end++
	}
	if end == start {
		return ""
	}
	return string(line[start:end])
}

func parseAMBR(line []byte) (AMBR, bool) {
	dnn := fieldValue(line, "dnn")
	if dnn == "" || strings.EqualFold(dnn, "ims") {
		return AMBR{}, false
	}
	ambr := AMBR{
		DLValue: fieldValue(line, "session_ambr_dl"),
		DLUnit:  fieldValue(line, "session_ambr_dl_unit"),
		ULValue: fieldValue(line, "session_ambr_ul"),
		ULUnit:  fieldValue(line, "session_ambr_ul_unit"),
	}
	return ambr, ambr.complete()
}

func fieldValue(line []byte, key string) string {
	searchFrom := 0
	for searchFrom < len(line) {
		rel := indexFoldASCII(line[searchFrom:], key)
		if rel < 0 {
			return ""
		}
		idx := searchFrom + rel
		if idx > 0 && isKeyChar(line[idx-1]) {
			searchFrom = idx + 1
			continue
		}
		pos := idx + len(key)
		if pos < len(line) && isKeyChar(line[pos]) {
			searchFrom = idx + 1
			continue
		}
		for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
			pos++
		}
		if pos >= len(line) || line[pos] != '=' {
			searchFrom = idx + 1
			continue
		}
		pos++
		for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
			pos++
		}
		quote := byte(0)
		if pos < len(line) && (line[pos] == '\'' || line[pos] == '"') {
			quote = line[pos]
			pos++
		}
		end := pos
		for end < len(line) {
			if quote != 0 {
				if line[end] == quote {
					break
				}
			} else if line[end] == ' ' || line[end] == '\t' || line[end] == ',' || line[end] == '\r' {
				break
			}
			end++
		}
		return string(line[pos:end])
	}
	return ""
}

func isKeyChar(v byte) bool {
	return v == '_' || v >= '0' && v <= '9' || v >= 'a' && v <= 'z' || v >= 'A' && v <= 'Z'
}

func containsFoldASCII(data []byte, token string) bool {
	return indexFoldASCII(data, token) >= 0
}

func indexFoldASCII(data []byte, token string) int {
	if len(token) == 0 {
		return 0
	}
	for i := 0; i+len(token) <= len(data); i++ {
		matched := true
		for j := range token {
			a, b := data[i+j], token[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

// ClearKeyLogCache truncates only the two fixed QCI/AMBR source logs.
func ClearKeyLogCache() (KeyLogClearResult, error) {
	return clearKeyLogFiles(keyLogFiles)
}

func clearKeyLogFiles(paths []string) (KeyLogClearResult, error) {
	var result KeyLogClearResult
	var errs []error
	for _, path := range paths {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Truncate(path, 0); err != nil {
			errs = append(errs, err)
			continue
		}
		result.Files++
		result.Bytes += info.Size()
	}
	return result, errors.Join(errs...)
}

// AMBRToMbps normalizes a raw AMBR value to Mbps.
func AMBRToMbps(value, unit string) string {
	n, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return value
	}
	base, ok := ambrUnitToMbps(unit)
	if !ok {
		return value
	}
	return formatMbps(n * base)
}

func ambrUnitToMbps(unit string) (float64, bool) {
	if m := ambrParenRegex.FindStringSubmatch(unit); len(m) == 3 {
		rate, err := strconv.ParseFloat(m[1], 64)
		if err == nil {
			switch strings.ToLower(m[2]) {
			case "k":
				return rate / 1000, true
			case "g":
				return rate * 1000, true
			case "m", "":
				return rate, true
			}
		}
	}

	u := strings.TrimSpace(unit)
	if code, ok := leadingPositiveInt(u); ok {
		if kbps := ambrUnitCodeToKbps(code); kbps > 0 {
			return kbps / 1000, true
		}
	}

	switch strings.ToLower(u) {
	case "kbps", "kb/s", "k":
		return 0.001, true
	case "gbps", "gb/s", "g":
		return 1000, true
	case "mbps", "mb/s", "m", "":
		return 1, true
	}
	return 0, false
}

func leadingPositiveInt(value string) (int, bool) {
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(value[:end])
	return n, err == nil && n > 0
}

func ambrUnitCodeToKbps(code int) float64 {
	switch code {
	case 1:
		return 1
	case 2:
		return 4
	case 3:
		return 16
	case 4:
		return 64
	case 5:
		return 256
	case 6:
		return 1000
	case 7:
		return 4000
	case 8:
		return 16000
	case 9:
		return 64000
	case 10:
		return 256000
	case 11:
		return 1000000
	case 12:
		return 4000000
	case 13:
		return 16000000
	case 14:
		return 64000000
	case 15:
		return 256000000
	}
	return 0
}

func formatMbps(n float64) string {
	if n == float64(int64(n)) {
		return strconv.FormatInt(int64(n), 10)
	}
	return strconv.FormatFloat(n, 'f', 2, 64)
}
