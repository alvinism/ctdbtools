package accuraterip

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/rand"
	"testing"

	"ctdbtools/internal/toc"
)

// parityGoldenHash feeds deterministic pseudo-random audio through the parity
// pipeline and hashes the syndromes it produces at several offsets and npar
// settings. The expected hashes were recorded from the original byte-based
// implementation, so any optimisation must reproduce them bit for bit.
func parityGoldenHash(t *testing.T, npar, pregap int) string {
	t.Helper()
	const frames = 300
	layout := toc.Layout{
		FirstAudio: 1, AudioTracks: 2, Leadout: frames,
		Tracks: []toc.Track{
			{Start: 0, Length: 140, IsAudio: true, Pregap: pregap},
			{Start: 140, Length: frames - 140, IsAudio: true},
		},
	}
	stride := 5880
	p := NewProcessor(layout, stride, stride, npar, true)
	rng := rand.New(rand.NewSource(42))
	for track := 1; track <= 2; track++ {
		p.StartTrack(track, -1, -1)
		n := layout.Tracks[track-1].Length * 588
		buf := make([]uint32, 0, 7919) // odd chunk size exercises boundaries
		for n > 0 {
			k := min(n, cap(buf))
			buf = buf[:k]
			for i := range buf {
				buf[i] = rng.Uint32()
			}
			p.Feed(buf)
			n -= k
		}
	}

	h := sha256.New()
	put := func(syn [][]uint16) {
		binary.Write(h, binary.LittleEndian, int32(len(syn)))
		for _, row := range syn {
			binary.Write(h, binary.LittleEndian, row)
		}
	}
	put(p.Syndrome())
	put(p.TailSyndrome())
	ps := p.Parity().State()
	for _, off := range []int{0, 1, -1, 6, -6, 30, -30, 667, -667, 2939, -2939} {
		put(ps.SyndromeWithOffset(off, -1))
		put(ps.SyndromeWithOffset(off, 7))
		binary.Write(h, binary.LittleEndian, ps.SyndromeFirstRow(off))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestParityGolden(t *testing.T) {
	cases := []struct {
		npar, pregap int
		want         string
	}{
		{16, 0, "2244cabdee732e354d0e47da62e4afc3adc4f41e6bc6d93c46d55b880f817fb1"},
		{8, 0, "9aa229e04b22e86d4355aca1b7aa00e9de7abcf60c129c4ae63df895a4e5f46f"},
		{16, 33, "118fc86e809df781f868e545a62c0bd2b38581437864499231d698cab6848790"},
	}
	for _, c := range cases {
		if got := parityGoldenHash(t, c.npar, c.pregap); got != c.want {
			t.Errorf("npar=%d pregap=%d: hash %s, want %s", c.npar, c.pregap, got, c.want)
		}
	}
}
