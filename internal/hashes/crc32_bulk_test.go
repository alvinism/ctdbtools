package hashes

import (
	"math/rand"
	"testing"
)

func TestBulkCRCMatchesUpdate16(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for trial := 0; trial < 200; trial++ {
		n := rng.Intn(3000)
		s := make([]uint32, n)
		for i := range s {
			switch rng.Intn(4) {
			case 0:
				s[i] = 0 // both words zero
			case 1:
				s[i] = rng.Uint32() & 0xffff // right word zero
			case 2:
				s[i] = rng.Uint32() &^ 0xffff // left word zero
			default:
				s[i] = rng.Uint32()
			}
		}
		seed, seedN := rng.Uint32(), rng.Intn(100)

		want, wantWN, wantN := seed, seed, seedN
		for _, v := range s {
			lo, hi := uint16(v), uint16(v>>16)
			want = Update16(Update16(want, lo), hi)
			if lo != 0 {
				wantWN = Update16(wantWN, lo)
				wantN++
			}
			if hi != 0 {
				wantWN = Update16(wantWN, hi)
				wantN++
			}
		}
		if got := UpdateSamples(seed, s); got != want {
			t.Fatalf("UpdateSamples = %08x, want %08x", got, want)
		}
		if got, gotN := UpdateSamplesNonZero(seed, seedN, s); got != wantWN || gotN != wantN {
			t.Fatalf("UpdateSamplesNonZero = %08x/%d, want %08x/%d", got, gotN, wantWN, wantN)
		}
	}
}
