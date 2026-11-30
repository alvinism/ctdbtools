package repair

import (
	"math/rand"
	"strings"
	"testing"

	"ctdbtools/internal/network"
)

func cand(num, conf, errs int, canRepair bool, trackErrors ...int) *RepairCandidate {
	return &RepairCandidate{
		Entry:       &network.CTDBEntry{Confidence: conf},
		Index:       num - 1,
		Number:      num,
		ErrorCount:  errs,
		CanRepair:   canRepair,
		TrackErrors: trackErrors,
		Reason:      map[bool]string{false: "too many errors"}[canRepair],
	}
}

func TestSelectAuto(t *testing.T) {
	t.Run("perfect match wins", func(t *testing.T) {
		c := []*RepairCandidate{cand(1, 10, 5, true, 5), cand(2, 3, 0, true, 0)}
		got, err := SelectAuto(c, nil)
		if err != nil || got != c[1] {
			t.Fatalf("got %+v, %v; want entry #2", got, err)
		}
	})

	t.Run("repairable top entry", func(t *testing.T) {
		c := []*RepairCandidate{cand(1, 254, 31, true, 0, 31), cand(2, 2, 77, true, 46, 31)}
		got, err := SelectAuto(c, nil)
		if err != nil || got != c[0] {
			t.Fatalf("got %+v, %v; want entry #1", got, err)
		}
	})

	t.Run("top confidence not first in list", func(t *testing.T) {
		c := []*RepairCandidate{cand(1, 2, 77, true, 77), cand(2, 254, 31, true, 31)}
		got, err := SelectAuto(c, nil)
		if err != nil || got != c[1] {
			t.Fatalf("got %+v, %v; want entry #2", got, err)
		}
	})

	// Regression: v0.2.10 could not analyse the confidence-254 entry of a disc
	// and silently fell back to a confidence-2 variant, rewriting a track that
	// was already AccurateRip-correct.
	t.Run("unrepairable top entry is not silently skipped", func(t *testing.T) {
		c := []*RepairCandidate{cand(1, 254, -1, false, 0, 0), cand(2, 2, 77, true, 46, 31)}
		got, err := SelectAuto(c, nil)
		if err == nil {
			t.Fatalf("selected entry #%d; want refusal", got.Number)
		}
		for _, want := range []string{"#1 (confidence 254)", "too many errors", "#2 (confidence 2)", "without --auto"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err, want)
			}
		}
	})

	t.Run("tied top confidence prefers repairable", func(t *testing.T) {
		c := []*RepairCandidate{cand(1, 5, -1, false, 0), cand(2, 5, 3, true, 3)}
		got, err := SelectAuto(c, nil)
		if err != nil || got != c[1] {
			t.Fatalf("got %+v, %v; want entry #2", got, err)
		}
	})

	t.Run("refuses to modify tracks matching a higher-confidence entry", func(t *testing.T) {
		// Only entry with parity is low-confidence; a higher-confidence entry
		// without parity says track 1 is already correct.
		c := []*RepairCandidate{cand(1, 2, 46, true, 46, 0)}
		matches := []EntryTrackMatch{
			{Entry: &network.CTDBEntry{Confidence: 200}, Tracks: []bool{true, false}},
			c[0].matchSelf(),
		}
		_, err := SelectAuto(c, matches)
		if err == nil || !strings.Contains(err.Error(), "track(s) 1") {
			t.Fatalf("err = %v; want conflict on track 1", err)
		}
	})

	t.Run("no candidates", func(t *testing.T) {
		if _, err := SelectAuto(nil, nil); err == nil {
			t.Fatal("want error")
		}
	})
}

func (c *RepairCandidate) matchSelf() EntryTrackMatch {
	return EntryTrackMatch{Entry: c.Entry, Tracks: make([]bool, len(c.TrackErrors))}
}

func TestConflictingTracks(t *testing.T) {
	sel := cand(2, 5, 10, true, 4, 0, 6)
	matches := []EntryTrackMatch{
		{Entry: &network.CTDBEntry{Confidence: 3}, Tracks: []bool{true, true, true}},  // lower: ignored
		{Entry: &network.CTDBEntry{Confidence: 50}, Tracks: []bool{false, true, true}}, // higher
	}
	got := ConflictingTracks(sel, matches)
	if len(got) != 1 || got[0] != 3 {
		t.Fatalf("got %v, want [3] (track 2 has no corrections, track 1 has no higher match)", got)
	}
}

// TestAnalyzeEntryEmptySyndrome: when the syndromes cannot be compared,
// AnalyzeEntry must not report ErrorCount 0, which callers treat as a perfect
// match ("No errors detected").
func TestAnalyzeEntryEmptySyndrome(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	samples := make([]uint32, testFrames*588)
	for i := range samples {
		samples[i] = rng.Uint32()
	}
	proc := feedProcessor(t, samples)
	entry := &network.CTDBEntry{Stride: testStride, Npar: testNpar, CRC32: 0xdeadbeef}

	c, err := AnalyzeEntry(proc, entry, [][]uint16{}, offsetTestLayout(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.CanRepair || c.ErrorCount != -1 || c.Reason == "" {
		t.Fatalf("got {CanRepair:%v ErrorCount:%d Reason:%q}, want {false -1 non-empty}", c.CanRepair, c.ErrorCount, c.Reason)
	}
	if got, err := SelectAuto([]*RepairCandidate{c}, nil); err == nil {
		t.Fatalf("SelectAuto picked %+v; want refusal", got)
	}
}

// TestAnalyzeEntryUnrepairableReason: a rip that differs everywhere must be
// reported as unrepairable with a row count, not as "(no errors)".
func TestAnalyzeEntryUnrepairableReason(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	n := testFrames * 588
	ref := make([]uint32, n)
	other := make([]uint32, n)
	for i := range ref {
		ref[i] = rng.Uint32()
		other[i] = rng.Uint32()
	}
	refProc := feedProcessor(t, ref)
	ctdbSyn := refProc.Parity().SyndromeWithOffset(0, testStride)
	entry := &network.CTDBEntry{Stride: testStride, Npar: testNpar, CRC32: refProc.DiscCTDBCRC(0, testStride, testStride)}

	c, err := AnalyzeEntry(feedProcessor(t, other), entry, ctdbSyn, offsetTestLayout(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.CanRepair || c.ErrorCount != -1 {
		t.Fatalf("got {CanRepair:%v ErrorCount:%d}, want {false -1}", c.CanRepair, c.ErrorCount)
	}
	if c.DiffRows != c.TotalRows || c.TotalRows != testStride {
		t.Errorf("DiffRows/TotalRows = %d/%d, want %d/%d", c.DiffRows, c.TotalRows, testStride, testStride)
	}
	if !strings.Contains(c.Reason, "too many errors") {
		t.Errorf("Reason = %q", c.Reason)
	}
}

// TestMatchEntryTracks checks per-track CRC matching, including at a non-zero
// offset, which the conflict guard relies on.
func TestMatchEntryTracks(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	n := testFrames * 588
	ref := make([]uint32, n)
	for i := range ref {
		ref[i] = rng.Uint32()
	}
	layout := offsetTestLayout()
	refProc := feedProcessor(t, ref)
	entry := &network.CTDBEntry{
		Stride:    testStride,
		Npar:      testNpar,
		CRC32:     refProc.DiscCTDBCRC(0, testStride, testStride),
		TrackCRCs: []uint32{refProc.TrackCTDBCRC(1, 0, testStride, testStride)},
	}

	rip := ripWithOffset(ref, -30)
	proc := feedProcessor(t, rip)
	hint := HintOffset(proc, entry, 0, layout, nil)
	if hint != 30 {
		t.Fatalf("HintOffset = %d, want 30", hint)
	}
	if m := MatchEntryTracks(proc, entry, layout, hint); !m.Tracks[0] {
		t.Error("clean shifted rip should match at hint offset")
	}
	if m := MatchEntryTracks(proc, entry, layout, 0); !m.Tracks[0] {
		t.Error("clean shifted rip should match via offset search")
	}

	rip[40000] ^= 1
	if m := MatchEntryTracks(feedProcessor(t, rip), entry, layout, hint); m.Tracks[0] {
		t.Error("damaged rip must not match")
	}
}
