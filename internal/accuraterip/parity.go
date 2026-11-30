package accuraterip

import (
	"unsafe"

	"ctdbtools/internal/parity"
)

// littleEndian reports whether uint16 lanes within a uint64 are in
// little-endian order, which the 64-bit syndromeCalc path relies on.
var littleEndian = func() bool {
	x := uint16(1)
	return *(*byte)(unsafe.Pointer(&x)) == 1
}()

// ParityState holds parity buffers and encode tables for stride-based parity generation.
// This mirrors CueTools AccurateRipVerify parity tracking.
type ParityState struct {
	Stride     int
	LastStride int
	// Parity holds stride rows of MaxNpar GF(2^16) parity words (row-major).
	// CUETools stores the same data as a byte buffer of little-endian words.
	Parity  []uint16
	MaxNpar int

	// enc is the encode table flattened to [byte][lo/hi][MaxNpar]:
	// enc[(b*2+k)*MaxNpar+j] == parity.Galois16.MakeEncodeTable(MaxNpar)[b][k][j].
	enc []uint16

	leadIn      []uint16
	leadOut     []uint16
	strideCount int // (finalSampleCount - pregap*588) * 2 / stride

	// Tracking state from CueTools
	pregap           int // in frames (typically TOC.Pregap)
	finalSampleCount int // total audio samples (AudioLength * 588)
	sampleCount      int // current sample position (0-based, includes pregap)
}

// NewParityState initializes parity buffer and encode table for given stride/npar.
// pregap is in frames, finalSampleCount is total audio samples (AudioLength * 588).
func NewParityState(stride, npar, pregap, finalSampleCount int) *ParityState {
	// stridecount = ((finalSampleCount - pregap*588) * 2) / stride - 2
	// The -2 accounts for leadin and leadout strides excluded from RS codeword.
	// This matches CueTools CDRepair.cs:30.
	dataSamples := finalSampleCount - pregap*588
	strideCount := 1
	if stride > 0 && dataSamples > 0 {
		strideCount = (dataSamples*2)/stride - 2
	}

	ps := &ParityState{
		Stride:           stride,
		LastStride:       stride,
		MaxNpar:          npar,
		Parity:           make([]uint16, stride*npar),
		enc:              flattenEncodeTable(parity.Galois16.MakeEncodeTable(npar), npar),
		leadIn:           make([]uint16, maxInt(4096*4, stride*2)),
		leadOut:          make([]uint16, maxInt(4096*4, stride+stride)),
		strideCount:      strideCount,
		pregap:           pregap,
		finalSampleCount: finalSampleCount,
		sampleCount:      0,
	}
	return ps
}

// setLastStride sets the last-stride length and sizes the lead-out buffer to
// hold stride+laststride words, as CUETools does (AccurateRip.cs:
// leadout_len = Math.Max(4096*4, stride + laststride)). SyndromeWithOffset
// reads leadOut[LastStride+Stride-part-1]; with a smaller buffer those words
// were never stored and the correction was silently skipped. Must be called
// before any samples are added.
func (ps *ParityState) setLastStride(lastStride int) {
	ps.LastStride = lastStride
	if need := maxInt(4096*4, ps.Stride+lastStride); len(ps.leadOut) < need {
		ps.leadOut = make([]uint16, need)
	}
}

// AddSamples updates parity buffer with a chunk of samples.
// This mirrors CueTools AccurateRipVerify.Write and CalculateCRCs.
//
// The parity window is controlled by currentStride:
//   - currentSample = sampleCount - pregap*588 (can be negative in pregap)
//   - currentStride = (currentSample * 2) / stride
//   - Parity is accumulated when 1 <= currentStride <= stridecount
//
// Lead-in/out buffers use word-based indexing matching CueTools:
//   - Lead-in: index = currentSample*2 + wordOffset
//   - Lead-out: index = (finalSampleCount - sampleCount)*2 - wordOffset - 1
func (ps *ParityState) AddSamples(samples []uint32) {
	// Fast path: away from the lead-in and lead-out buffers, a sample only
	// feeds parity, and whether it does is a simple range check on
	// currentSample. These bounds are exact for the conditions below (stride,
	// laststride and both buffer lengths are even):
	//   lead-in written   iff 0 <= currentSample < len(leadIn)/2
	//   lead-out written  iff (finalSampleCount-sampleCount)*2 < len(leadOut)+2
	//   parity            iff stride/2 <= currentSample < (strideCount+1)*stride/2
	pregapSamples := ps.pregap * 588
	leadInEnd := len(ps.leadIn) / 2
	fastEnd := ps.finalSampleCount - (len(ps.leadOut)+2)/2 + 1 // sampleCount < fastEnd: no lead-out writes
	parStart := ps.Stride / 2
	parEnd := (ps.strideCount + 1) * ps.Stride / 2
	canFast := ps.Stride > 0 && ps.Stride%2 == 0 && len(ps.leadOut)%2 == 0

	for i := 0; i < len(samples); {
		cs := ps.sampleCount - pregapSamples
		if canFast && cs >= leadInEnd && ps.sampleCount < fastEnd {
			n := min(len(samples)-i, fastEnd-ps.sampleCount)
			a := max(0, parStart-cs)
			b := min(n, parEnd-cs)
			if a < b {
				part := ((cs + a) * 2) % ps.Stride // even, so part+1 < stride
				for _, s := range samples[i+a : i+b] {
					ps.syndromeCalc(part, uint16(s&0xffff))
					ps.syndromeCalc(part+1, uint16(s>>16))
					part += 2
					if part >= ps.Stride {
						part -= ps.Stride
					}
				}
			}
			ps.sampleCount += n
			i += n
			continue
		}
		ps.addSampleSlow(samples[i])
		i++
	}
}

// addSampleSlow is the general per-sample update, including the lead-in and
// lead-out buffers (CueTools AccurateRipVerify.Write / CalculateCRCs).
func (ps *ParityState) addSampleSlow(s uint32) {
	{
		// CueTools: currentSample = _sampleCount - 588 * TOC.Pregap
		currentSample := ps.sampleCount - ps.pregap*588

		// Fill lead-in buffer (CueTools: AccurateRip.cs:611-612)
		// for (int i = Math.Max(0, -currentSample*2); i < Math.Min(leadin.Length - currentSample*2, copyCount*2); i++)
		//     leadin[currentSample * 2 + i] = ((ushort*)samples)[i];
		wordStart := maxInt(0, -currentSample*2)
		wordEnd := minInt(len(ps.leadIn)-currentSample*2, 2) // 2 words per sample
		for wi := wordStart; wi < wordEnd; wi++ {
			pos := currentSample*2 + wi
			if pos >= 0 && pos < len(ps.leadIn) {
				if wi == 0 {
					ps.leadIn[pos] = uint16(s & 0xffff)
				} else {
					ps.leadIn[pos] = uint16(s >> 16)
				}
			}
		}

		// Fill lead-out buffer (CueTools: AccurateRip.cs:614-618)
		// for (int i = Math.Max(0, (finalSampleCount - sampleCount)*2 - leadout.Length); i < copyCount*2; i++)
		//     remaining = (finalSampleCount - sampleCount)*2 - i - 1
		//     leadout[remaining] = ((ushort*)samples)[i];
		remainingWords := (ps.finalSampleCount - ps.sampleCount) * 2
		wordStart = maxInt(0, remainingWords-len(ps.leadOut))
		for wi := wordStart; wi < 2; wi++ {
			remaining := remainingWords - wi - 1
			if remaining >= 0 && remaining < len(ps.leadOut) {
				if wi == 0 {
					ps.leadOut[remaining] = uint16(s & 0xffff)
				} else {
					ps.leadOut[remaining] = uint16(s >> 16)
				}
			}
		}

		// CueTools: currentPart = currentSample < 0 ? 0 : (currentSample * 2) % stride
		currentPart := 0
		if currentSample >= 0 {
			currentPart = (currentSample * 2) % ps.Stride
		}

		// CueTools: currentStride = (currentSample * 2) / stride
		// doPar = currentStride >= 1 && currentStride <= stridecount && calcParity
		currentStride := 0
		if currentSample > 0 && ps.Stride > 0 {
			currentStride = (currentSample * 2) / ps.Stride
		}
		doParity := currentStride >= 1 && currentStride <= ps.strideCount

		if doParity {
			// Process low word (left channel) using LFSR-style encoding
			ps.syndromeCalc(currentPart, uint16(s&0xffff))

			// Process high word (right channel) at next stride position
			nextPart := (currentPart + 1) % ps.Stride
			ps.syndromeCalc(nextPart, uint16(s>>16))
		}

		ps.sampleCount++
	}
}

// flattenEncodeTable lays out tab[b][k][j] contiguously for cache-friendly,
// bounds-check-free access in syndromeCalc.
func flattenEncodeTable(tab [][][]uint16, npar int) []uint16 {
	out := make([]uint16, 256*2*npar)
	for b := 0; b < 256; b++ {
		for k := 0; k < 2; k++ {
			copy(out[(b*2+k)*npar:], tab[b][k][:npar])
		}
	}
	return out
}

// syndromeCalc performs LFSR-style Reed-Solomon parity accumulation.
// This mirrors CueTools AccurateRip.cs SyndromeCalc8/SyndromeCalc16.
//
// The algorithm:
//  1. XOR input sample with first parity word
//  2. Look up encode table entries for both bytes of the XORed value
//  3. Shift parity buffer left by 1 position
//  4. XOR in the encode table values
//
// This is systematic RS encoding where each sample contributes to the syndrome
// through polynomial division in GF(2^16).
func (ps *ParityState) syndromeCalc(part int, sample uint16) {
	n := ps.MaxNpar
	if n == 16 && littleEndian {
		// Same update as the loop below, on four 64-bit words per row as in
		// CUETools SyndromeCalc16: shifting the row left by one uint16 is a
		// 16-bit right shift of each little-endian word plus the low lane of
		// the next word.
		w := (*[4]uint64)(unsafe.Pointer(&ps.Parity[part*16]))
		v := uint16(w[0]) ^ sample
		lo := (*[4]uint64)(unsafe.Pointer(&ps.enc[int(v&0xff)*32]))
		hi := (*[4]uint64)(unsafe.Pointer(&ps.enc[int(v>>8)*32+16]))
		w[0] = (w[0]>>16 | w[1]<<48) ^ lo[0] ^ hi[0]
		w[1] = (w[1]>>16 | w[2]<<48) ^ lo[1] ^ hi[1]
		w[2] = (w[2]>>16 | w[3]<<48) ^ lo[2] ^ hi[2]
		w[3] = w[3]>>16 ^ lo[3] ^ hi[3]
		return
	}
	switch n {
	case 16:
		wr := (*[16]uint16)(ps.Parity[part*16:])
		v := wr[0] ^ sample
		lo := (*[16]uint16)(ps.enc[int(v&0xff)*32:])
		hi := (*[16]uint16)(ps.enc[int(v>>8)*32+16:])
		for j := 0; j < 15; j++ {
			wr[j] = wr[j+1] ^ lo[j] ^ hi[j]
		}
		wr[15] = lo[15] ^ hi[15]
	case 8:
		wr := (*[8]uint16)(ps.Parity[part*8:])
		v := wr[0] ^ sample
		lo := (*[8]uint16)(ps.enc[int(v&0xff)*16:])
		hi := (*[8]uint16)(ps.enc[int(v>>8)*16+8:])
		for j := 0; j < 7; j++ {
			wr[j] = wr[j+1] ^ lo[j] ^ hi[j]
		}
		wr[7] = lo[7] ^ hi[7]
	default:
		wr := ps.Parity[part*n : part*n+n]
		v := wr[0] ^ sample
		lo := ps.enc[int(v&0xff)*2*n : int(v&0xff)*2*n+n]
		hi := ps.enc[int(v>>8)*2*n+n : int(v>>8)*2*n+2*n]
		for j := 0; j < n-1; j++ {
			wr[j] = wr[j+1] ^ lo[j] ^ hi[j]
		}
		wr[n-1] = lo[n-1] ^ hi[n-1]
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Syndrome returns the syndrome matrix for current parity buffer.
func (ps *ParityState) Syndrome() [][]uint16 {
	return parity.Parity2Syndrome16(ps.Stride, ps.Stride, ps.MaxNpar, ps.MaxNpar, ps.Parity, 0)
}

// SyndromeFirstRow returns only the first syndrome row for fast offset detection.
// This is O(npar²) per offset instead of O(stride × npar²) for full syndrome.
// This mirrors CUETools GetSyndrome(npar, 1, -offset) used in FindOffset.
func (ps *ParityState) SyndromeFirstRow(offset int) []uint16 {
	return ps.SyndromeFirstRowN(offset, ps.MaxNpar)
}

// SyndromeFirstRowN is SyndromeFirstRow limited to the first npar syndrome
// columns (npar <= MaxNpar). Each column is computed independently, so the
// result equals the first npar columns of SyndromeFirstRow at lower cost.
func (ps *ParityState) SyndromeFirstRowN(offset, npar int) []uint16 {
	if npar <= 0 || npar > ps.MaxNpar {
		return nil
	}

	// Check offset is within buffer bounds
	maxOffset := len(ps.leadIn) / 4
	if offset > maxOffset || offset < -maxOffset {
		return nil
	}

	// Compute just row 0 with offset adjustment
	syn := parity.Parity2SyndromeRow16(0, ps.Stride, npar, ps.MaxNpar, ps.Parity, -offset*2)
	if syn == nil {
		return nil
	}

	g := parity.Galois16

	// Apply lead-in/lead-out adjustment for row 0 only
	part2 := 0
	part := (part2 + offset*2 + ps.Stride) % ps.Stride
	if part < 0 {
		part += ps.Stride
	}

	if part < offset*2 {
		leadOutIdx := ps.LastStride - part - 1
		leadInIdx := ps.Stride + part
		if leadOutIdx >= 0 && leadOutIdx < len(ps.leadOut) && leadInIdx >= 0 && leadInIdx < len(ps.leadIn) {
			for i := 0; i < npar; i++ {
				synI := int(syn[i])
				synI = g.MulExp(synI, i)
				synI ^= int(ps.leadOut[leadOutIdx]) ^ g.MulExp(int(ps.leadIn[leadInIdx]), (i*ps.strideCount)%g.MaxVal())
				syn[i] = uint16(synI)
			}
		}
	}
	if part >= ps.Stride+offset*2 {
		leadOutIdx := ps.LastStride + ps.Stride - part - 1
		leadInIdx := part
		if leadOutIdx >= 0 && leadOutIdx < len(ps.leadOut) && leadInIdx >= 0 && leadInIdx < len(ps.leadIn) {
			for i := 0; i < npar; i++ {
				synI := int(syn[i])
				synI ^= int(ps.leadOut[leadOutIdx]) ^ g.MulExp(int(ps.leadIn[leadInIdx]), (i*ps.strideCount)%g.MaxVal())
				synI = g.DivExp(synI, i)
				syn[i] = uint16(synI)
			}
		}
	}

	return syn
}

// SyndromeWithOffset adjusts syndrome for drive offset using lead-in/out buffers.
// This mirrors CueTools AccurateRipVerify.GetSyndrome.
//
// The problem: Different CD drives read at different offsets. If we computed
// syndrome at offset 0, but the CTDB entry was submitted at offset +667, the
// syndromes won't match even for identical audio.
//
// The solution: Use lead-in and lead-out buffers to adjust the syndrome.
// - Lead-in buffer: Samples at the start of the disc (before first track data)
// - Lead-out buffer: Samples at the end of the disc (after last track data)
//
// When adjusting for offset:
// - Positive offset: Include samples from lead-out, exclude from lead-in
// - Negative offset: Include samples from lead-in, exclude from lead-out
//
// The adjustment uses Galois field arithmetic to "rotate" the syndrome:
//
//	synI = g.MulExp(synI, i)  // multiply by α^i
//	synI ^= leadOut[...] ^ g.MulExp(leadIn[...], (i*strideCount)%max)
//
// This allows comparing syndromes computed at different offsets without
// reprocessing the entire audio file.
func (ps *ParityState) SyndromeWithOffset(offset int, strides int) [][]uint16 {
	return ps.SyndromeWithOffsetN(offset, strides, ps.MaxNpar)
}

// SyndromeWithOffsetN is SyndromeWithOffset limited to the first npar
// syndrome columns (npar <= MaxNpar). CTDB entries usually carry npar 8 while
// the local accumulator runs at 16; columns are independent, so this returns
// exactly the first npar columns of SyndromeWithOffset at about half the cost.
func (ps *ParityState) SyndromeWithOffsetN(offset, strides, npar int) [][]uint16 {
	if npar <= 0 || npar > ps.MaxNpar {
		return nil
	}
	if strides == -1 || strides == 0 {
		strides = ps.Stride
	}

	// Check offset is within buffer bounds
	// leadIn is at least max(4096*4, stride*2), leadOut is at least max(4096*4, stride+stride)
	maxOffset := len(ps.leadIn) / 4 // Conservative: allow offset*2 up to quarter of buffer
	if offset > maxOffset || offset < -maxOffset {
		return nil // Offset too large for buffer
	}

	syn := parity.Parity2Syndrome16(strides, ps.Stride, npar, ps.MaxNpar, ps.Parity, -offset*2)
	g := parity.Galois16
	// mirror CUETools AccurateRipVerify.GetSyndrome leadin/leadout adjustments
	for part2 := 0; part2 < strides; part2++ {
		part := (part2 + offset*2 + ps.Stride) % ps.Stride
		if part < 0 {
			part += ps.Stride
		}
		if part < offset*2 {
			leadOutIdx := ps.LastStride - part - 1
			leadInIdx := ps.Stride + part
			// Bounds check
			if leadOutIdx < 0 || leadOutIdx >= len(ps.leadOut) || leadInIdx < 0 || leadInIdx >= len(ps.leadIn) {
				continue
			}
			for i := 0; i < npar; i++ {
				synI := int(syn[part2][i])
				synI = g.MulExp(synI, i)
				synI ^= int(ps.leadOut[leadOutIdx]) ^ g.MulExp(int(ps.leadIn[leadInIdx]), (i*ps.strideCount)%g.MaxVal())
				syn[part2][i] = uint16(synI)
			}
		}
		if part >= ps.Stride+offset*2 {
			leadOutIdx := ps.LastStride + ps.Stride - part - 1
			leadInIdx := part
			// Bounds check
			if leadOutIdx < 0 || leadOutIdx >= len(ps.leadOut) || leadInIdx < 0 || leadInIdx >= len(ps.leadIn) {
				continue
			}
			for i := 0; i < npar; i++ {
				synI := int(syn[part2][i])
				// subtract leadout and leadin, then divide by a^i
				synI ^= int(ps.leadOut[leadOutIdx]) ^ g.MulExp(int(ps.leadIn[leadInIdx]), (i*ps.strideCount)%g.MaxVal())
				synI = g.DivExp(synI, i)
				syn[part2][i] = uint16(synI)
			}
		}
	}
	return syn
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
