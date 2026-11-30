package accuraterip

import (
	"math/rand"
	"testing"
)

// BenchmarkParityAddSamples measures parity accumulation throughput
// (npar 16, as used for verify/repair), per 588-sample CD frame.
func BenchmarkParityAddSamples(b *testing.B) {
	const n = 588 * 1000
	ps := NewParityState(5880*2, 16, 0, n)
	rng := rand.New(rand.NewSource(1))
	buf := make([]uint32, 588)
	for i := range buf {
		buf[i] = rng.Uint32()
	}
	b.SetBytes(588 * 4)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if ps.sampleCount >= n {
			ps.sampleCount = 0
		}
		ps.AddSamples(buf)
	}
}
