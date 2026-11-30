package accuraterip

import (
	"math/rand"
	"reflect"
	"testing"

	"ctdbtools/internal/toc"
)

// TestRollingFastPathEquivalence feeds identical audio with and without the
// run fast path and requires identical rolling CRC tables and results.
func TestRollingFastPathEquivalence(t *testing.T) {
	// Track lengths cover: shorter than the frame-450 window, the window
	// overlapping the tail, and long tracks.
	lengths := []int{300, 460, 900, 2000}
	var tracks []toc.Track
	start := 0
	for _, l := range lengths {
		tracks = append(tracks, toc.Track{Start: start, Length: l, IsAudio: true})
		start += l
	}
	layout := toc.Layout{FirstAudio: 1, AudioTracks: len(lengths), Leadout: start, Tracks: tracks}

	rng := rand.New(rand.NewSource(7))
	audio := make([]uint32, start*588)
	for i := range audio {
		if rng.Intn(10) == 0 {
			audio[i] = rng.Uint32() & 0xffff0000 // some zero words
		} else {
			audio[i] = rng.Uint32()
		}
	}
	for i := 50000; i < 60000; i++ {
		audio[i] = 0 // a stretch of silence
	}

	run := func(slow bool) *Processor {
		rollingSlowOnly = slow
		defer func() { rollingSlowOnly = false }()
		p := NewProcessor(layout, 11760, 11760, 16, false)
		chunk := rand.New(rand.NewSource(3))
		pos := 0
		for tr := 1; tr <= len(lengths); tr++ {
			p.StartTrack(tr, -1, -1)
			n := lengths[tr-1] * 588
			for n > 0 {
				k := min(n, 1+chunk.Intn(20000))
				p.Feed(audio[pos : pos+k])
				pos += k
				n -= k
			}
		}
		return p
	}
	fast, slow := run(false), run(true)
	if !reflect.DeepEqual(fast.rolling, slow.rolling) {
		t.Fatal("rolling tables differ between fast and per-sample paths")
	}
	for tr := 0; tr <= len(lengths); tr++ {
		for _, off := range []int{0, 6, -667, 2000} {
			if fast.rolling.CTDBCRCWithOffset(tr, off, 5880, 5880, &layout) != slow.rolling.CTDBCRCWithOffset(tr, off, 5880, 5880, &layout) {
				t.Fatalf("CTDB CRC differs: track %d offset %d", tr, off)
			}
		}
	}
}
