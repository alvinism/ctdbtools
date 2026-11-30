package repair

import (
	"context"
	"encoding/binary"
	"math/rand"
	"os"
	"strings"
	"testing"

	"ctdbtools/internal/audio"
	"ctdbtools/internal/ingest"
	"ctdbtools/internal/parity"
	"ctdbtools/internal/toc"
)

// readWAVSamples returns the stereo samples of a canonical 44-byte-header WAV.
func readWAVSamples(t *testing.T, path string) []uint32 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pcm := b[44:]
	out := make([]uint32, len(pcm)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(pcm[i*4:])
	}
	return out
}

// TestSplitTrackWriteParallel: tracks written concurrently must contain
// exactly the source samples with every correction applied, including
// corrections on the first and last word of each track.
func TestSplitTrackWriteParallel(t *testing.T) {
	lengths := []int{3, 5, 2, 4} // frames
	var tracks []toc.Track
	pos := 0
	for _, l := range lengths {
		tracks = append(tracks, toc.Track{Start: pos, Length: l, IsAudio: true})
		pos += l
	}
	layout := toc.Layout{FirstAudio: 1, AudioTracks: len(lengths), Leadout: pos, Tracks: tracks}
	n := pos * 588

	rng := rand.New(rand.NewSource(9))
	src := make([]uint32, n)
	for i := range src {
		src[i] = rng.Uint32()
	}
	cache := ingest.NewSampleCache(int64(n))
	cache.Write(src)

	// Corrections at every track's first and last 16-bit word, plus a few inside.
	var corr []parity.ErrorCorrection
	start := 0
	for _, l := range lengths {
		end := start + l*588
		for _, w := range []int{start * 2, start*2 + 1, start*2 + 777, end*2 - 2, end*2 - 1} {
			corr = append(corr, parity.ErrorCorrection{Position: w, Magnitude: uint16(rng.Intn(65535) + 1)})
		}
		start = end
	}
	sortCorrections(corr)
	want := append([]uint32(nil), src...)
	for _, c := range corr {
		if c.Position%2 == 0 {
			want[c.Position/2] ^= uint32(c.Magnitude)
		} else {
			want[c.Position/2] ^= uint32(c.Magnitude) << 16
		}
	}

	dir := t.TempDir()
	opts := RepairOptions{Format: audio.FormatWAV, Force: true}
	paths, err := applyCorrectionsCachedSplitTrack(context.Background(), cache, dir, corr, layout, nil, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []uint32
	for _, p := range paths {
		got = append(got, readWAVSamples(t, p)...)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d samples, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sample %d = %08x, want %08x", i, got[i], want[i])
		}
	}

	// A correction beyond the audio is reported, as before.
	extra := append(append([]parity.ErrorCorrection(nil), corr...), parity.ErrorCorrection{Position: n*2 + 10, Magnitude: 1})
	if _, err := applyCorrectionsCachedSplitTrack(context.Background(), cache, t.TempDir(), extra, layout, nil, opts, nil); err == nil ||
		!strings.Contains(err.Error(), "not all corrections were applied: 1 remaining") {
		t.Fatalf("err = %v, want unapplied-correction error", err)
	}
}
