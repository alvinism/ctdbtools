package hashes

import (
	"hash/crc32"
	"unsafe"
)

// littleEndian reports whether a uint32 sample's bytes are laid out
// L-low, L-high, R-low, R-high in memory, matching the per-byte order Update16
// consumes (low word first, low byte first).
var littleEndian = func() bool {
	x := uint32(0x04030201)
	return *(*byte)(unsafe.Pointer(&x)) == 1
}()

// updateRaw advances a raw (non-inverted) CRC32 state over p. hash/crc32
// inverts the state before and after, so invert around it. Results equal
// repeated Update16 calls; hash/crc32 uses CRC32 instructions where available.
func updateRaw(crc uint32, p []byte) uint32 {
	return ^crc32.Update(^crc, crc32.IEEETable, p)
}

func sampleBytes(samples []uint32) []byte {
	if len(samples) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&samples[0])), len(samples)*4)
}

// UpdateSamples is equivalent to Update16(crc, lo) then Update16(crc, hi) for
// every stereo sample (lo = left = low 16 bits).
func UpdateSamples(crc uint32, samples []uint32) uint32 {
	if !littleEndian {
		for _, s := range samples {
			crc = Update16(crc, uint16(s))
			crc = Update16(crc, uint16(s>>16))
		}
		return crc
	}
	return updateRaw(crc, sampleBytes(samples))
}

// UpdateSamplesNonZero is the CRC "without nulls": like UpdateSamples but
// skipping 16-bit words that are zero, and counting the words included. It is
// equivalent to the per-word loop
//
//	if w != 0 { crc = Update16(crc, w); n++ }
//
// over lo, hi of each sample.
func UpdateSamplesNonZero(crc uint32, n int, samples []uint32) (uint32, int) {
	if len(samples) == 0 {
		return crc, n
	}
	if !littleEndian {
		for _, s := range samples {
			if lo := uint16(s); lo != 0 {
				crc = Update16(crc, lo)
				n++
			}
			if hi := uint16(s >> 16); hi != 0 {
				crc = Update16(crc, hi)
				n++
			}
		}
		return crc, n
	}
	b := sampleBytes(samples)
	words := unsafe.Slice((*uint16)(unsafe.Pointer(&samples[0])), len(samples)*2)
	start := -1 // first word of the current non-zero run
	for i, w := range words {
		if w != 0 {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			crc = updateRaw(crc, b[start*2:i*2])
			n += i - start
			start = -1
		}
	}
	if start >= 0 {
		crc = updateRaw(crc, b[start*2:])
		n += len(words) - start
	}
	return crc, n
}
