package shield

import (
	"fmt"
	"sort"
	"testing"
	"time"
)

// Measures the same deterministic evaluator used when restoring an archived screen.
func BenchmarkShieldReplay(b *testing.B) {
	c, e := fixture()
	samples := make([]time.Duration, 0, min(b.N, 10000))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		at := time.Now()
		if r := Evaluate(c, e); r.Verdict != "PASS" {
			b.Fatal(r.Verdict)
		}
		if len(samples) < cap(samples) {
			samples = append(samples, time.Since(at))
		}
	}
	b.StopTimer()
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	for _, p := range []int{50, 95, 99} {
		value := samples[(len(samples)*p+99)/100-1]
		b.ReportMetric(float64(value.Nanoseconds())/1000, fmt.Sprintf("p%d-us", p))
	}
}
