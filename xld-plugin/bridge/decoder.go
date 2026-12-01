package main

/*
#include <stdlib.h>
#include "ctdbbridge.h"

static int call_info(const CTDBDecoder *d, const char *path, int *rate, int *bits, int *effBits, int *ch, long long *frames) {
	return d->info(path, rate, bits, effBits, ch, frames);
}
static void *call_open(const CTDBDecoder *d, const char *path) { return d->open(path); }
static int call_read(const CTDBDecoder *d, void *h, short *buf, int frames) { return d->read(h, buf, frames); }
static void call_close(const CTDBDecoder *d, void *h) { d->close(h); }
static void call_progress(CTDBProgressFunc f, void *ctx, double fraction, const char *status) {
	f(ctx, fraction, status);
}
static int call_choose(const CTDBRepairHost *h, const char *report, int count) {
	return h->choose(h->context, report, count);
}
static char *call_extension(const CTDBRepairHost *h, char **error) { return h->extension(h->context, error); }
static int call_write(const CTDBRepairHost *h, const CTDBRepairFile *files, int count, char **error) {
	return h->write(h->context, files, count, error);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"io"
	"unsafe"

	"ctdbtools/internal/ingest"
	"ctdbtools/internal/repair"
)

// hostDecoder adapts the host's C decoder callbacks to ingest.ExternalDecoder.
type hostDecoder struct {
	c C.CTDBDecoder
}

func (h *hostDecoder) Info(ctx context.Context, path string) (ingest.AudioInfo, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var rate, bits, effBits, ch C.int
	var frames C.longlong
	if C.call_info(&h.c, cpath, &rate, &bits, &effBits, &ch, &frames) != 0 {
		return ingest.AudioInfo{}, fmt.Errorf("cannot open %s: no XLD decoder can read it", path)
	}
	return ingest.AudioInfo{
		SampleRate:    int(rate),
		BitsPerSample: int(bits),
		EffectiveBits: int(effBits),
		Channels:      int(ch),
		Samples:       int64(frames),
	}, nil
}

func (h *hostDecoder) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	handle := C.call_open(&h.c, cpath)
	if handle == nil {
		return nil, fmt.Errorf("cannot open %s: no XLD decoder can read it", path)
	}
	return &hostStream{dec: h, handle: handle, ctx: ctx, path: path}, nil
}

// hostStream reads 16-bit little-endian stereo PCM from a host decoder.
type hostStream struct {
	dec    *hostDecoder
	handle unsafe.Pointer
	ctx    context.Context
	path   string
}

func (s *hostStream) Read(p []byte) (int, error) {
	if s.handle == nil {
		return 0, io.ErrClosedPipe
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	frames := len(p) / 4
	if frames == 0 {
		return 0, io.ErrShortBuffer
	}
	// The host writes native-endian int16; every Mac XLD runs on is little-endian.
	n := C.call_read(&s.dec.c, s.handle, (*C.short)(unsafe.Pointer(&p[0])), C.int(frames))
	if n < 0 {
		return 0, fmt.Errorf("decode error in %s", s.path)
	}
	if n == 0 {
		return 0, io.EOF
	}
	return int(n) * 4, nil
}

func (s *hostStream) Close() error {
	if s.handle != nil {
		C.call_close(&s.dec.c, s.handle)
		s.handle = nil
	}
	return nil
}

func callProgress(f C.CTDBProgressFunc, ctx unsafe.Pointer, fraction float64, status string) {
	cs := C.CString(status)
	defer C.free(unsafe.Pointer(cs))
	C.call_progress(f, ctx, C.double(fraction), cs)
}

// repairHost adapts the host's C repair callbacks to repair.HostWriter.
type repairHost struct {
	c      C.CTDBRepairHost
	report func() string // the report text so far
}

// takeError converts and frees a malloc'd error string from the host.
func takeError(cerr *C.char, fallback string) error {
	if cerr == nil {
		return errors.New(fallback)
	}
	defer C.free(unsafe.Pointer(cerr))
	return errors.New(C.GoString(cerr))
}

func (h *repairHost) Extension(ctx context.Context) (string, error) {
	var cerr *C.char
	ext := C.call_extension(&h.c, &cerr)
	if ext == nil {
		return "", takeError(cerr, "no output format")
	}
	defer C.free(unsafe.Pointer(ext))
	return C.GoString(ext), nil
}

func (h *repairHost) choose(candidates []*repair.RepairCandidate) int {
	creport := C.CString(h.report())
	defer C.free(unsafe.Pointer(creport))
	return int(C.call_choose(&h.c, creport, C.int(len(candidates))))
}

func (h *repairHost) WriteFiles(ctx context.Context, files []repair.HostFile) error {
	if len(files) == 0 {
		return nil
	}
	// Everything handed to the host lives in C memory for the duration of the call.
	var allocs []unsafe.Pointer
	defer func() {
		for _, p := range allocs {
			C.free(p)
		}
	}()
	alloc := func(n int) unsafe.Pointer {
		p := C.malloc(C.size_t(max(n, 1)))
		allocs = append(allocs, p)
		return p
	}
	cstr := func(s string) *C.char {
		p := C.CString(s)
		allocs = append(allocs, unsafe.Pointer(p))
		return p
	}

	cfiles := (*C.CTDBRepairFile)(alloc(len(files) * C.sizeof_CTDBRepairFile))
	fileSlice := unsafe.Slice(cfiles, len(files))
	for i, f := range files {
		n := len(f.Corrections)
		positions := (*C.int)(alloc(n * C.sizeof_int))
		magnitudes := (*C.ushort)(alloc(n * C.sizeof_ushort))
		ps := unsafe.Slice(positions, n)
		ms := unsafe.Slice(magnitudes, n)
		for k, c := range f.Corrections {
			ps[k] = C.int(c.Position)
			ms[k] = C.ushort(c.Magnitude)
		}
		fileSlice[i] = C.CTDBRepairFile{
			track:      C.int(f.Track),
			source:     cstr(f.SourcePath),
			output:     cstr(f.OutputPath),
			length:     C.longlong(f.Length),
			count:      C.int(n),
			positions:  positions,
			magnitudes: magnitudes,
		}
	}

	var cerr *C.char
	if C.call_write(&h.c, cfiles, C.int(len(files)), &cerr) != 0 {
		return takeError(cerr, "the host could not write the repaired files")
	}
	return nil
}
