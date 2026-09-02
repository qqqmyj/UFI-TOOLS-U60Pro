package device

import (
	"runtime"
	"testing"
)

func TestParseCPUSampleLine(t *testing.T) {
	tests := []struct {
		line string
		kind int
		want CPUSample
	}{
		{"cpu  100 2 30 400 5 6 7 8 9 10", 1, CPUSample{100, 2, 30, 400, 5, 6, 7, 8}},
		{"cpu3 25 1 7 100 2 3 4 5", 2, CPUSample{25, 1, 7, 100, 2, 3, 4, 5}},
		{"intr 123", 0, CPUSample{}},
		{"cpux 1 2 3", 0, CPUSample{}},
	}
	for _, tt := range tests {
		got, kind := parseCPUSampleLine([]byte(tt.line))
		if kind != tt.kind || got != tt.want {
			t.Errorf("parseCPUSampleLine(%q) = (%+v, %d), want (%+v, %d)", tt.line, got, kind, tt.want, tt.kind)
		}
	}
}

func TestCPUUsageSamplerUsesSuccessiveCounters(t *testing.T) {
	sampler := cpuUsageSampler{}
	first := CPUSamples{
		Aggregate: CPUSample{User: 20, System: 10, Idle: 70},
		PerCore:   []CPUSample{{User: 10, System: 5, Idle: 35}},
	}
	second := CPUSamples{
		Aggregate: CPUSample{User: 50, System: 20, Idle: 130},
		PerCore:   []CPUSample{{User: 25, System: 10, Idle: 65}},
	}

	total, cores := sampler.sample(first)
	if total != 0 || len(cores) != 1 || cores[0] != 0 {
		t.Fatalf("first sample = %v, %v; want zero baseline", total, cores)
	}

	total, cores = sampler.sample(second)
	if total != 40 || len(cores) != 1 || cores[0] != 40 {
		t.Fatalf("second sample = %v, %v; want 40%%", total, cores)
	}
}

func TestCPUUsageSamplerDoesNotAdvanceOnSameTick(t *testing.T) {
	sampler := cpuUsageSampler{}
	first := CPUSamples{Aggregate: CPUSample{User: 20, Idle: 80}}
	sameTick := CPUSamples{Aggregate: CPUSample{User: 20, Idle: 80}}
	next := CPUSamples{Aggregate: CPUSample{User: 30, Idle: 90}}

	sampler.sample(first)
	total, _ := sampler.sample(sameTick)
	if total != 0 {
		t.Fatalf("same-tick sample = %v, want 0", total)
	}
	total, _ = sampler.sample(next)
	if total != 50 {
		t.Fatalf("next sample = %v, want 50%%", total)
	}
}

func BenchmarkReadCPUSamples(b *testing.B) {
	if runtime.GOOS != "linux" {
		b.Skip("requires /proc/stat")
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ReadCPUSamples(); err != nil {
			b.Fatal(err)
		}
	}
}
