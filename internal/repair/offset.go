package repair

import (
	"sort"

	"ctdbtools/internal/accuraterip"
	"ctdbtools/internal/parity"
)

// OffsetCandidates returns the offsets (in the SyndromeWithOffset argument
// convention) at which the local rip may align with a CTDB entry, best first.
//
// It follows CUETools CDRepair.FindOffset: every offset in the CTDB window
// [1-stride/2, stride/2) is tested using only the first syndrome row, which
// costs O(npar²) per offset instead of O(stride·npar²) for a full syndrome.
//
//   - If an offset's first row matches exactly, only that offset is returned
//     (offset 0 is checked first as the common case).
//   - Otherwise every offset whose first-row error syndrome decodes to between
//     1 and npar/2 errors (with all error positions found) is returned,
//     ordered by error count, ties in search order.
//
// CUETools keeps only the single offset with the fewest errors and requires
// fewer than npar/2 of them, because it has no second check. Callers here
// confirm each candidate with a full-syndrome check, so we keep all candidates
// up to the full correction capacity npar/2: everything CUETools would accept
// is still found (with the same offset), and rips CUETools gives up on can
// still be verified.
//
// exact reports whether the single returned offset is an exact first-row
// match. stridecount is the RS codeword length used for the Chien search.
func OffsetCandidates(ps *accuraterip.ParityState, ctdbRow0 []uint16, stride, npar, stridecount int) (offsets []int, exact bool) {
	if ps == nil || len(ctdbRow0) < npar || npar <= 0 {
		return nil, false
	}

	if row := ps.SyndromeFirstRowN(0, npar); row != nil && FirstRowMatch(row, ctdbRow0, npar) {
		return []int{0}, true
	}

	type cand struct{ offset, errors int }
	var cands []cand
	rs := parity.NewRsDecode(npar)
	errSyn := make([]int, npar)
	sigma := make([]int, npar+1)
	half := stride / 2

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
			// Exact first-row match: as unambiguous as it gets.
			return []int{offset}, true
		}
		for i := range sigma {
			sigma[i] = 0
		}
		n := rs.CalcSigmaMBM(errSyn, sigma)
		if n < 1 || n > npar/2 {
			continue
		}
		if rs.ChienSearch(sigma, stridecount, n) == nil {
			continue
		}
		cands = append(cands, cand{offset, n})
	}

	sort.SliceStable(cands, func(i, j int) bool { return cands[i].errors < cands[j].errors })
	out := make([]int, len(cands))
	for i, c := range cands {
		out[i] = c.offset
	}
	return out, false
}
