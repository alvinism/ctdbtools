package ingest

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"
)

// AudioInfo describes an audio file as reported by an ExternalDecoder.
type AudioInfo struct {
	SampleRate    int   // Hz
	BitsPerSample int   // bits per sample the file declares
	EffectiveBits int   // bits actually used by the audio (16 for 16-bit audio padded to 24)
	Channels      int   // channel count
	Samples       int64 // exact length in sample frames
}

// ExternalDecoder replaces ffmpeg/ffprobe as the source of audio. It is used
// when ctdbtools runs inside a host that has its own decoders (the XLD
// plugin). The CLI never sets one.
type ExternalDecoder interface {
	// Info reports the format and exact length of the file at path.
	Info(ctx context.Context, path string) (AudioInfo, error)
	// Open returns the whole file decoded as 16-bit little-endian stereo PCM.
	Open(ctx context.Context, path string) (io.ReadCloser, error)
}

var (
	externalMu      sync.RWMutex
	externalDecoder ExternalDecoder
)

// SetExternalDecoder installs d as the decoder for all audio access; nil
// restores ffmpeg.
func SetExternalDecoder(d ExternalDecoder) {
	externalMu.Lock()
	externalDecoder = d
	externalMu.Unlock()
}

func external() ExternalDecoder {
	externalMu.RLock()
	defer externalMu.RUnlock()
	return externalDecoder
}

// externalInfo returns the external decoder's info for path, or ok=false when
// no external decoder is installed.
func externalInfo(ctx context.Context, path string) (info AudioInfo, ok bool, err error) {
	d := external()
	if d == nil {
		return AudioInfo{}, false, nil
	}
	info, err = d.Info(ctx, path)
	return info, true, err
}

// OpenPCM returns path decoded as 16-bit little-endian stereo PCM at 44.1 kHz,
// from the external decoder if one is installed and from ffmpeg otherwise.
// Closing the reader releases the decoder.
func OpenPCM(ctx context.Context, path string) (io.ReadCloser, error) {
	if d := external(); d != nil {
		info, err := d.Info(ctx, path)
		if err != nil {
			return nil, err
		}
		// ffmpeg ("-ac 2") would up/downmix other layouts; that mix is not
		// reproducible here, and such a file is not CD audio anyway.
		if info.Channels != 2 {
			return nil, fmt.Errorf("source audio is not in CD format: expected 2 channels, got %d (%s)", info.Channels, path)
		}
		return d.Open(ctx, path)
	}
	r, cmd, err := PCMStream(ctx, path)
	if err != nil {
		return nil, err
	}
	return &ffmpegStream{ReadCloser: r, cmd: cmd}, nil
}

// ffmpegStream ties an ffmpeg process to its stdout pipe.
type ffmpegStream struct {
	io.ReadCloser
	cmd *exec.Cmd
}

func (s *ffmpegStream) Close() error {
	err := s.ReadCloser.Close()
	if s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	s.cmd.Wait()
	return err
}
