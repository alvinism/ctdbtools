package accuraterip

import (
	"math/rand"
	"slices"
	"testing"
)

// TestAddSamplesFastPathEquivalence feeds identical audio through AddSamples
// (fast path + slow path) and through addSampleSlow one sample at a time, and
// requires identical parity and lead-in/lead-out buffers.
func TestAddSamplesFastPathEquivalence(t *testing.T) {
	cases := []struct {
		stride, lastStride, npar, pregap, frames int
	}{
		{11760, 11760, 16, 0, 300},
		{11760, 22344, 16, 0, 209}, // long last stride
		{11760, 11760, 8, 33, 300}, // pregap, npar 8
		{5880, 5880 + 1176, 16, 2, 157},
		{11760, 11760, 16, 0, 25}, // tiny disc: strideCount < 1
	}
	for _, c := range cases {
		fsc := c.frames * 588
		fast := NewParityState(c.stride, c.npar, c.pregap, fsc)
		fast.setLastStride(c.lastStride)
		slow := NewParityState(c.stride, c.npar, c.pregap, fsc)
		slow.setLastStride(c.lastStride)

		rng := rand.New(rand.NewSource(int64(c.frames)))
		samples := make([]uint32, fsc)
		for i := range samples {
			samples[i] = rng.Uint32()
		}
		for pos := 0; pos < fsc; {
			k := min(fsc-pos, 1+rng.Intn(20000))
			fast.AddSamples(samples[pos : pos+k])
			pos += k
		}
		for _, s := range samples {
			slow.addSampleSlow(s)
		}
		if fast.sampleCount != slow.sampleCount ||
			!slices.Equal(fast.Parity, slow.Parity) ||
			!slices.Equal(fast.leadIn, slow.leadIn) ||
			!slices.Equal(fast.leadOut, slow.leadOut) {
			t.Errorf("case %+v: fast path differs from per-sample path", c)
		}
	}
}
