package ingest

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// CheckDependencies verifies that required external tools (ffmpeg, ffprobe) are available.
// Returns an error with a helpful message if any dependency is missing.
func CheckDependencies() error {
	if external() != nil {
		return nil
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg not found in PATH: please install ffmpeg, if you already have it installed, ensure it is in your PATH")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return fmt.Errorf("ffprobe not found in PATH: please install ffmpeg, if you already have it installed, ensure it is in your PATH")
	}
	return nil
}

// PCMStream invokes ffmpeg to decode an input file to 16-bit stereo PCM @ 44.1kHz, returning a reader.
func PCMStream(ctx context.Context, input string) (io.ReadCloser, *exec.Cmd, error) {
	args := []string{
		"-threads", "0",          // Auto-detect optimal thread count
		"-probesize", "32768",    // Reduce from 5MB default for faster format detection
		"-analyzeduration", "500000", // 500ms max analysis time
		"-v", "quiet",
		"-i", input,
		"-f", "s16le",
		"-ac", "2",
		"-ar", "44100",
		"pipe:1",
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return stdout, cmd, nil
}

// pcmBytePool holds scratch byte buffers for PCMChunk. Allocating a fresh
// buffer per call (64 KiB for a 16384-sample chunk) forced a large-object
// allocation and zeroing on every read, which dominated decode-side CPU time.
var pcmBytePool = sync.Pool{New: func() any { b := make([]byte, 0, 16384*4); return &b }}

// PCMChunk reads little-endian stereo samples from reader into a uint32 slice (L low16 | R high16).
// count is number of stereo samples to read.
func PCMChunk(r io.Reader, buf []uint32) (int, error) {
	bp := pcmBytePool.Get().(*[]byte)
	defer pcmBytePool.Put(bp)
	if cap(*bp) < len(buf)*4 {
		*bp = make([]byte, len(buf)*4)
	}
	byteBuf := (*bp)[:len(buf)*4]

	n, err := io.ReadFull(r, byteBuf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return 0, err
	}
	samples := n / 4
	// Each stereo sample is 4 little-endian bytes L0 L1 R0 R1, which read as a
	// little-endian uint32 is exactly L | R<<16.
	for i := 0; i < samples; i++ {
		buf[i] = binary.LittleEndian.Uint32(byteBuf[i*4:])
	}
	if err == io.ErrUnexpectedEOF || err == io.EOF {
		return samples, io.EOF
	}
	return samples, nil
}

// ProbeSampleRate uses ffprobe to get the sample rate of an audio file in Hz.
func ProbeSampleRate(ctx context.Context, input string) (int, error) {
	if info, ok, err := externalInfo(ctx, input); ok {
		return info.SampleRate, err
	}
	args := []string{
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=sample_rate",
		"-of", "default=noprint_wrappers=1:nokey=1",
		input,
	}
	cmd := exec.CommandContext(ctx, "ffprobe", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	rateStr := strings.TrimSpace(out.String())
	rate, err := strconv.Atoi(rateStr)
	if err != nil {
		return 0, fmt.Errorf("failed to parse sample rate %q: %w", rateStr, err)
	}
	return rate, nil
}

// ProbeBitDepth uses ffprobe to get the bit depth of an audio file.
// It queries both bits_per_raw_sample and bits_per_sample, preferring
// bits_per_raw_sample when valid (more accurate for FLAC 24-bit).
// Returns 0, nil when neither field provides a valid depth (metadata unavailable).
func ProbeBitDepth(ctx context.Context, input string) (int, error) {
	if info, ok, err := externalInfo(ctx, input); ok {
		return info.BitsPerSample, err
	}
	args := []string{
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=bits_per_raw_sample,bits_per_sample",
		"-of", "default=noprint_wrappers=1:nokey=1",
		input,
	}
	cmd := exec.CommandContext(ctx, "ffprobe", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var rawDepth, sampleDepth int
	if len(lines) >= 1 {
		rawDepth, _ = strconv.Atoi(strings.TrimSpace(lines[0]))
	}
	if len(lines) >= 2 {
		sampleDepth, _ = strconv.Atoi(strings.TrimSpace(lines[1]))
	}
	if rawDepth > 0 {
		return rawDepth, nil
	}
	if sampleDepth > 0 {
		return sampleDepth, nil
	}
	return 0, nil
}

// ProbeEffectiveBitDepth decodes a short segment of audio as s32le and determines
// the effective bit depth by checking which bits are actually used.
// This detects padded audio (e.g., 16-bit CD audio stored in a 24-bit container).
func ProbeEffectiveBitDepth(ctx context.Context, input string) (int, error) {
	if info, ok, err := externalInfo(ctx, input); ok {
		return info.EffectiveBits, err
	}
	args := []string{
		"-v", "error",
		"-i", input,
		"-t", "2",
		"-f", "s32le",
		"pipe:1",
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("failed to decode audio: %w", err)
	}
	if len(out) < 4 {
		return 0, fmt.Errorf("no audio samples decoded from %s", input)
	}

	// OR all sample values to build a bitmask of used bits
	var mask uint32
	for i := 0; i+3 < len(out); i += 4 {
		v := uint32(out[i]) | uint32(out[i+1])<<8 | uint32(out[i+2])<<16 | uint32(out[i+3])<<24
		mask |= v
	}

	// In s32le, ffmpeg left-aligns samples.
	// 16-bit audio: low 16 bits are always zero.
	// 24-bit audio: low 8 bits are always zero, but bits 8-15 may be non-zero.
	if mask&0xFFFF == 0 {
		return 16, nil
	}
	if mask&0xFF == 0 {
		return 24, nil
	}
	return 32, nil
}

// ValidateCDFormat checks that an audio file is in CD format (44100 Hz, 16-bit).
// Returns nil if valid, or an error with a descriptive message if not.
func ValidateCDFormat(ctx context.Context, path string) error {
	rate, err := ProbeSampleRate(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to probe audio format of %s: %w", path, err)
	}
	if rate != 44100 {
		return fmt.Errorf("source audio is not in CD format: expected 44100 Hz sample rate, got %d Hz (%s)", rate, path)
	}
	// Fast path: if metadata says 16-bit, no need to decode
	depth, err := ProbeBitDepth(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to probe audio format of %s: %w", path, err)
	}
	if depth == 16 {
		return nil
	}
	// depth > 16: container is >16 bit — check if audio data is effectively 16-bit (padded)
	// depth == 0: metadata unavailable (e.g. WMA) — must decode to determine bit depth
	effDepth, err := ProbeEffectiveBitDepth(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to probe audio format of %s: %w", path, err)
	}
	if effDepth > 16 {
		return fmt.Errorf("source audio is not in CD format: expected 16-bit audio, got %d-bit (%s)", effDepth, path)
	}
	return nil
}

// ProbeSampleCount uses ffprobe to get the exact number of samples in an audio file.
// Unlike ProbeDurationFrames (which rounds to CD frames), this returns the exact sample count
// from container metadata via duration_ts (e.g., FLAC STREAMINFO, WAV data chunk size).
// No floating-point rounding is involved.
//
// Returns 0, nil when the exact sample count cannot be determined from metadata
// (e.g., WMA uses time_base=1/1000 so duration_ts is in milliseconds, not samples).
// Callers should fall back to frame-based duration when this returns 0.
func ProbeSampleCount(ctx context.Context, input string) (int64, error) {
	if info, ok, err := externalInfo(ctx, input); ok {
		return info.Samples, err
	}
	args := []string{
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=duration_ts,sample_rate,time_base",
		"-of", "default=noprint_wrappers=1",
		input,
	}
	cmd := exec.CommandContext(ctx, "ffprobe", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	// Parse key=value pairs (output order varies by format)
	fields := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			fields[k] = v
		}
	}
	durationTS, err := strconv.ParseInt(fields["duration_ts"], 10, 64)
	if err != nil {
		return 0, nil
	}
	sampleRate, err := strconv.Atoi(fields["sample_rate"])
	if err != nil || sampleRate <= 0 {
		return 0, nil
	}
	// Parse time_base fraction (e.g., "1/44100")
	tbParts := strings.SplitN(fields["time_base"], "/", 2)
	if len(tbParts) != 2 {
		return 0, nil
	}
	tbNum, err1 := strconv.Atoi(tbParts[0])
	tbDen, err2 := strconv.Atoi(tbParts[1])
	if err1 != nil || err2 != nil || tbNum != 1 || tbDen <= 0 {
		return 0, nil
	}
	// Only return duration_ts as exact sample count when time_base = 1/sample_rate
	if tbDen != sampleRate {
		return 0, nil
	}
	return durationTS, nil
}

// ProbeDurationFrames uses ffprobe to get the duration of an audio file in CD frames (1/75 sec).
func ProbeDurationFrames(ctx context.Context, input string) (int, error) {
	if info, ok, err := externalInfo(ctx, input); ok {
		// Round to the nearest CD frame, as the ffprobe path does.
		return int((info.Samples + 294) / 588), err
	}
	args := []string{
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		input,
	}
	cmd := exec.CommandContext(ctx, "ffprobe", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	durStr := strings.TrimSpace(out.String())
	dur, err := strconv.ParseFloat(durStr, 64)
	if err != nil {
		return 0, err
	}
	// Convert seconds to CD frames (75 Hz)
	frames := int(dur*75 + 0.5) // round to nearest
	return frames, nil
}
