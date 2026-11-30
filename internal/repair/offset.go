package repair

import (
	"sort"

	"ctdbtools/internal/accuraterip"
	"ctdbtools/internal/parity"
)

// OffsetCandidates returns the offsets (in the SyndromeWithOffset argument
// convention) at which the local rip may align with a CTDB entry, best first.
// Every candidate must still be confirmed by a full-syndrome check.
//
// Like CUETools CDRepair.FindOffset it tests every offset in the CTDB window
// [1-stride/2, stride/2) using only the first syndrome row, which costs
// O(npar²) per offset instead of O(stride·npar²) for a full syndrome. Unlike
// FindOffset it does not stop at the first exact first-row match: the window
// is in samples (two 16-bit words) while the parity period is stride words,
// so it spans almost two periods and each alignment appears twice, stride/2
// samples apart. When the disc's lead-in and lead-out are silent the first
// row cannot tell the two apart, and only the full check can.
//
// An offset is a candidate when its first-row error syndrome is zero, or
// decodes (Berlekamp-Massey + Chien finds all roots) under the same rule the
// full check applies to every row (DetectErrorsWithOffset /
// CalculateCorrections). Any offset that would pass the full check therefore
// is a candidate, so confirming candidates in order finds every offset a
// full-syndrome scan of the window would.
//
// Candidates are ordered by first-row error count, then by |offset|, then by
// search order. firstExact is the first exact match in the previous search
// order (offset 0, then ascending), kept for callers' fallbacks; hasExact
// reports whether there was one.
func OffsetCandidates(ps *accuraterip.ParityState, ctdbRow0 []uint16, stride, npar, stridecount int) (offsets []int, firstExact int, hasExact bool) {
	if ps == nil || len(ctdbRow0) < npar || npar <= 0 {
		return nil, 0, false
	}

	type cand struct{ offset, errors int }
	var cands []cand
	rs := parity.NewRsDecode(npar)
	errSyn := make([]int, npar)
	sigma := make([]int, npar+1)
	half := stride / 2

	// Offset 0 is tested in the same loop as every other offset; only the
	// firstExact fallback gives it priority (as the previous search did).
	exactAt0 := false
	for offset := 1 - half; offset < half; offset++ {
		row := ps.SyndromeFirstRowN(offset, npar)
		if row == nil {
			continue
		}
		nz := 0
		for i := 0; i < npar; i++ {
			v := row[i] ^ ctdbRow0[i]
			errSyn[i] = int(v)
			nz |= int(v)
		}
		if nz == 0 {
			cands = append(cands, cand{offset, 0})
			if offset == 0 {
				exactAt0 = true
			} else if !hasExact {
				firstExact, hasExact = offset, true
			}
			continue
		}
		for i := range sigma {
			sigma[i] = 0
		}
		n := rs.CalcSigmaMBM(errSyn, sigma)
		if n < 0 {
			continue
		}
		if rs.ChienSearch(sigma, stridecount, n) == nil {
			continue
		}
		cands = append(cands, cand{offset, n})
	}

	if exactAt0 {
		firstExact, hasExact = 0, true
	}

	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].errors != cands[j].errors {
			return cands[i].errors < cands[j].errors
		}
		return abs(cands[i].offset) < abs(cands[j].offset)
	})
	offsets = make([]int, len(cands))
	for i, c := range cands {
		offsets[i] = c.offset
	}
	return offsets, firstExact, hasExact
}
