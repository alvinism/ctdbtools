package repair

import (
	"math/rand"
	"testing"

	"ctdbtools/internal/accuraterip"
	"ctdbtools/internal/network"
	"ctdbtools/internal/parity"
)

func randomDisc(seed int64) []uint32 {
	rng := rand.New(rand.NewSource(seed))
	ref := make([]uint32, testFrames*588)
	for i := range ref {
		ref[i] = rng.Uint32()
	}
	return ref
}

func feedProcessorStride(t *testing.T, samples []uint32, stride int) *accuraterip.Processor {
	t.Helper()
	proc := accuraterip.NewProcessor(offsetTestLayout(), stride, stride, 16, true)
	proc.StartTrack(1, -1, -1)
	proc.Feed(samples)
	return proc
}

// row0Word returns a 16-bit word index in the input stream whose errors land in
// syndrome row 0 when the local rip is aligned with SyndromeWithOffset(off):
// error positions are erroffi = stride + gfPos*stride + part2 + off*2.
func row0Word(stride, off, k int) int {
	return stride + k*stride + off*2
}

func corruptWord(samples []uint32, word int, mask uint16) {
	if word%2 == 0 {
		samples[word/2] ^= uint32(mask)
	} else {
		samples[word/2] ^= uint32(mask) << 16
	}
}

// TestSyndromeNColumns: the npar-limited syndrome variants return exactly the
// first npar columns of the full syndrome.
func TestSyndromeNColumns(t *testing.T) {
	ps := feedProcessor(t, randomDisc(10)).Parity().State()
	for _, off := range []int{0, 7, -7, 1000, -2939} {
		full := ps.SyndromeWithOffset(off, testStride)
		part := ps.SyndromeWithOffsetN(off, testStride, 8)
		for r := range full {
			for c := 0; c < 8; c++ {
				if full[r][c] != part[r][c] {
					t.Fatalf("off=%d row=%d col=%d: %04x != %04x", off, r, c, part[r][c], full[r][c])
				}
			}
		}
		fr, pr := ps.SyndromeFirstRow(off), ps.SyndromeFirstRowN(off, 8)
		for c := 0; c < 8; c++ {
			if fr[c] != pr[c] {
				t.Fatalf("first row off=%d col=%d differs", off, c)
			}
		}
	}
}

// repairCase builds a reference disc and a shifted rip with errors placed in
// syndrome row 0, then checks the offset is found and the rip fully repaired.
func repairCase(t *testing.T, stride, driveOffset, row0Errors int) {
	t.Helper()
	ref := randomDisc(20)
	n := len(ref)
	refProc := feedProcessorStride(t, ref, stride)
	ctdbSyn := refProc.Parity().State().SyndromeWithOffsetN(0, stride, testNpar)
	entry := &network.CTDBEntry{Stride: stride, Npar: testNpar, CRC32: refProc.DiscCTDBCRC(0, stride, stride)}
	strideCount := (n*2)/stride - 2

	clean := ripWithOffset(ref, driveOffset)
	damaged := append([]uint32(nil), clean...)
	want := -driveOffset
	for k := 0; k < row0Errors; k++ {
		corruptWord(damaged, row0Word(stride, want, 2+k*3), 0x5a5a)
	}
	proc := feedProcessorStride(t, damaged, stride)
	ps := proc.Parity().State()

	// Precondition: the errors really are in row 0 (no exact first-row match).
	if FirstRowMatch(ps.SyndromeFirstRowN(want, testNpar), ctdbSyn[0], testNpar) {
		t.Fatal("test setup: errors did not land in syndrome row 0")
	}

	cands, exact := OffsetCandidates(ps, ctdbSyn[0], stride, testNpar, strideCount)
	if exact || len(cands) == 0 || cands[0] != want {
		t.Fatalf("OffsetCandidates = %v (exact=%v), want %d first", cands, exact, want)
	}

	off := resolveOffset(proc, entry, ctdbSyn, stride, stride, strideCount, 0)
	if off != want {
		t.Fatalf("resolveOffset = %d, want %d", off, want)
	}
	localSyn := ps.SyndromeWithOffsetN(off, stride, testNpar)
	corr, errCount, err := parity.NewRsDecode(testNpar).CalculateCorrections(localSyn, ctdbSyn, stride, strideCount, 0, off)
	if err != nil {
		t.Fatalf("CalculateCorrections: %v", err)
	}
	if errCount != row0Errors {
		t.Errorf("errCount = %d, want %d", errCount, row0Errors)
	}
	repaired := applyCorrections(damaged, corr)
	for i := range repaired {
		if repaired[i] != clean[i] {
			t.Fatalf("sample %d not repaired", i)
		}
	}
}

// Errors in row 0 at a non-zero offset: the previous repair offset search only
// accepted an exact first-row match and fell back to offset 0.
func TestOffsetRow0Errors(t *testing.T) {
	for _, d := range []int{-6, 102} {
		repairCase(t, testStride, d, 1)
		repairCase(t, testStride, d, 3)
	}
}

// Exactly npar/2 errors in row 0: correctable, but CUETools FindOffset only
// accepts fewer than npar/2. Our candidates are confirmed by a full check, so
// we accept up to npar/2.
func TestOffsetRow0FullCapacity(t *testing.T) {
	repairCase(t, testStride, 30, testNpar/2)
}

// An offset outside the old ±2939 verify search window but inside the CTDB
// window ±(stride/2-1) for stride 11760.
func TestOffsetBeyondARWindow(t *testing.T) {
	repairCase(t, 11760, 4000, 2)
	repairCase(t, 11760, -5000, 1)
}

// Unrelated audio yields no confirmed offset.
func TestOffsetNoMatch(t *testing.T) {
	refProc := feedProcessor(t, randomDisc(30))
	ctdbSyn := refProc.Parity().State().SyndromeWithOffsetN(0, testStride, testNpar)
	proc := feedProcessor(t, randomDisc(31))
	strideCount := (testFrames*588*2)/testStride - 2
	cands, exact := OffsetCandidates(proc.Parity().State(), ctdbSyn[0], testStride, testNpar, strideCount)
	if exact {
		t.Fatal("unexpected exact match")
	}
	rs := parity.NewRsDecode(testNpar)
	for _, off := range cands {
		local := proc.Parity().State().SyndromeWithOffsetN(off, testStride, testNpar)
		if _, _, err := rs.CalculateCorrections(local, ctdbSyn, testStride, strideCount, 0, off); err == nil {
			t.Fatalf("offset %d wrongly passed the full check", off)
		}
	}
}
