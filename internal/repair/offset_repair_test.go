package repair

import (
	"fmt"
	"math/rand"
	"testing"

	"ctdbtools/internal/accuraterip"
	"ctdbtools/internal/network"
	"ctdbtools/internal/parity"
	"ctdbtools/internal/toc"
)

// Synthetic disc parameters for the offset-repair tests. Real CTDB entries use
// stride 5880; a short disc keeps the test fast while still giving a few dozen
// RS codeword rows.
const (
	testStride = 5880
	testNpar   = 8
	testFrames = 200 // 200 * 588 = 117600 stereo samples
)

func offsetTestLayout() toc.Layout {
	return toc.Layout{
		FirstAudio:  1,
		AudioTracks: 1,
		Leadout:     testFrames,
		Tracks: []toc.Track{
			{Start: 0, Length: testFrames, IsAudio: true, Pregap: 0},
		},
	}
}

// feedProcessor runs samples through a parity-enabled processor.
func feedProcessor(t *testing.T, samples []uint32) *accuraterip.Processor {
	t.Helper()
	proc := accuraterip.NewProcessor(offsetTestLayout(), testStride, testStride, testNpar, true)
	proc.StartTrack(1, -1, -1)
	proc.Feed(samples)
	return proc
}

// ripWithOffset simulates a drive whose read is shifted by driveOffset samples
// relative to the reference: rip[i] = ref[i+driveOffset]. Samples pulled from
// outside the disc read as silence.
func ripWithOffset(ref []uint32, driveOffset int) []uint32 {
	rip := make([]uint32, len(ref))
	for i := range rip {
		if j := i + driveOffset; j >= 0 && j < len(ref) {
			rip[i] = ref[j]
		}
	}
	return rip
}

// applyCorrections XORs corrections (positions in 16-bit words) into samples.
func applyCorrections(samples []uint32, corrections []parity.ErrorCorrection) []uint32 {
	out := append([]uint32(nil), samples...)
	for _, c := range corrections {
		idx, hi := c.Position/2, c.Position%2 == 1
		if idx < 0 || idx >= len(out) {
			continue
		}
		if hi {
			out[idx] ^= uint32(c.Magnitude) << 16
		} else {
			out[idx] ^= uint32(c.Magnitude)
		}
	}
	return out
}

// TestRepairNonZeroOffset is an end-to-end regression test for the drive-offset
// sign bugs fixed in 9512ff8: a rip with a non-zero drive offset and a few
// corrupted samples must be detected at the right offset, align with the CTDB
// syndrome, and have its corrections land on exactly the corrupted samples.
//
// Before the fix, the offset search returned the negated offset (so the
// aligned syndrome was garbage and RS decode failed), and CalculateCorrections
// placed corrections 2*offset words away from the real errors.
func TestRepairNonZeroOffset(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	n := testFrames * 588
	ref := make([]uint32, n)
	for i := range ref {
		ref[i] = rng.Uint32()
	}

	// The CTDB entry carries the reference rip's syndrome at offset 0.
	refProc := feedProcessor(t, ref)
	ctdbSyn := refProc.Parity().SyndromeWithOffset(0, testStride)
	entry := &network.CTDBEntry{
		Stride: testStride,
		Npar:   testNpar,
		CRC32:  refProc.DiscCTDBCRC(0, testStride, testStride),
	}

	for _, driveOffset := range []int{-6, 6, -667, 102} {
		t.Run(fmt.Sprintf("drive%+d", driveOffset), func(t *testing.T) {
			clean := ripWithOffset(ref, driveOffset)

			// Corrupt a handful of words well inside the parity window, in
			// different stride rows and on both channels.
			damaged := append([]uint32(nil), clean...)
			for _, idx := range []int{10000, 33333, 61234, 90001} {
				damaged[idx] ^= 0x1234_0000
			}
			damaged[50000] ^= 0x0000_beef

			proc := feedProcessor(t, damaged)

			// 1. Offset resolution returns the SyndromeWithOffset argument that
			//    aligns this rip with the reference.
			strideCount := (n*2)/testStride - 2
			offset := resolveOffset(proc, entry, ctdbSyn, testStride, testStride, strideCount, 0)
			//    With rip[i] = ref[i+d], the aligning argument is -d.
			if offset != -driveOffset {
				t.Fatalf("resolveOffset = %d, want %d (drive offset %d)", offset, -driveOffset, driveOffset)
			}

			// The undamaged rip must align perfectly at the detected offset;
			// this pins down the sign convention independently of RS decoding.
			cleanSyn := feedProcessor(t, clean).Parity().SyndromeWithOffset(offset, testStride)
			if !parity.IsZeroSyndrome(parity.XORSyndromes(cleanSyn, ctdbSyn)) {
				t.Fatalf("clean rip does not align with CTDB at detected offset %d (drive offset %d)", offset, driveOffset)
			}

			// 2. Corrections computed at that offset hit exactly the damage.
			localSyn := proc.Parity().SyndromeWithOffset(offset, testStride)
			pregap16 := 0
			rs := parity.NewRsDecode(testNpar)
			corrections, errCount, err := rs.CalculateCorrections(localSyn, ctdbSyn, testStride, strideCount, pregap16, offset)
			if err != nil {
				t.Fatalf("CalculateCorrections failed at offset %d: %v", offset, err)
			}
			if errCount != 5 {
				t.Errorf("expected 5 errors, got %d", errCount)
			}

			repaired := applyCorrections(damaged, corrections)
			for i := range repaired {
				if repaired[i] != clean[i] {
					t.Fatalf("sample %d not repaired: got %08x want %08x (offset %d)", i, repaired[i], clean[i], offset)
				}
			}

			// 3. AnalyzeEntry (what the repair command uses) agrees.
			cand, err := AnalyzeEntry(proc, entry, ctdbSyn, offsetTestLayout(), 0)
			if err != nil {
				t.Fatalf("AnalyzeEntry: %v", err)
			}
			if !cand.CanRepair || cand.Offset != offset || cand.ErrorCount != 5 {
				t.Errorf("AnalyzeEntry = {CanRepair:%v Offset:%d ErrorCount:%d}, want {true %d 5}",
					cand.CanRepair, cand.Offset, cand.ErrorCount, offset)
			}
		})
	}
}
