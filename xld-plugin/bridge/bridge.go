// Package main is the C ABI bridge between the ctdbtools Go core and the XLD
// plugin bundle. It is built with -buildmode=c-archive and linked into the
// Objective-C bundle. It must live inside the ctdbtools module because it
// imports ctdbtools/internal/... packages.
package main

/*
#include <stdlib.h>
#include "ctdbbridge.h"
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"ctdbtools/internal/cli"
	"ctdbtools/internal/ingest"
	"ctdbtools/internal/progress"
	"ctdbtools/internal/version"
)

var (
	// runMu serialises runs: the core writes its report to one shared writer.
	runMu sync.Mutex

	jobsMu sync.Mutex
	jobs   = map[int]context.CancelFunc{}
)

// CTDBToolsVersion returns the ctdbtools core version. Caller frees with free().
//
//export CTDBToolsVersion
func CTDBToolsVersion() *C.char {
	return C.CString(version.Version)
}

// CTDBSetDecoder installs the host's decoders in place of ffmpeg. The struct
// is copied. Call once before any other function.
//
//export CTDBSetDecoder
func CTDBSetDecoder(d *C.CTDBDecoder) {
	if d == nil {
		ingest.SetExternalDecoder(nil)
		return
	}
	ingest.SetExternalDecoder(&hostDecoder{c: *d})
}

// runJob runs fn as cancellable job `job`, one job at a time, with the core's
// report captured. It returns the report text (possibly partial) and sets
// *errOut if fn failed. Both strings are malloc'd.
func runJob(job C.int, errOut **C.char, fn func(ctx context.Context, report func() string) error) (out *C.char) {
	var buf bytes.Buffer
	var bufMu sync.Mutex
	fail := func(err error) {
		if errOut != nil && *errOut == nil {
			*errOut = C.CString(err.Error())
		}
	}
	// A Go panic must not take XLD down with it.
	defer func() {
		if r := recover(); r != nil {
			fail(fmt.Errorf("internal error: %v", r))
		}
		bufMu.Lock()
		out = C.CString(buf.String())
		bufMu.Unlock()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobsMu.Lock()
	jobs[int(job)] = cancel
	jobsMu.Unlock()
	defer func() {
		jobsMu.Lock()
		delete(jobs, int(job))
		jobsMu.Unlock()
	}()

	runMu.Lock()
	defer runMu.Unlock()
	if ctx.Err() != nil {
		fail(errCancelled)
		return
	}

	prev := cli.SetOutput(&lockedWriter{w: &buf, mu: &bufMu})
	defer cli.SetOutput(prev)
	err := fn(ctx, func() string {
		bufMu.Lock()
		defer bufMu.Unlock()
		return buf.String()
	})
	if err != nil {
		if ctx.Err() != nil {
			err = errCancelled
		}
		fail(err)
	}
	return
}

var errCancelled = errors.New("cancelled")

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// classifyPath sorts path into a CUE file or a directory, as the CLI does.
func classifyPath(path string) (cuePath, dirPath string, err error) {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return "", "", err
	case info.IsDir():
		return "", path, nil
	case strings.HasSuffix(strings.ToLower(path), ".cue"):
		return path, "", nil
	}
	return "", "", fmt.Errorf("path must be a CUE file (.cue) or directory: %s", path)
}

func progressCallback(fn C.CTDBProgressFunc, ctx unsafe.Pointer) progress.Callback {
	if fn == nil {
		return nil
	}
	return func(s progress.State) error {
		callProgress(fn, ctx, s.Percent, s.Status)
		return nil
	}
}

// CTDBVerify verifies the rip at path (a .cue file or a directory) against
// CTDB and AccurateRip, as "ctdbtools verify" does. It blocks until done; call
// it off the main thread.
//
// Returns the report text; on failure it also sets *errOut (the report then
// holds whatever was printed before the failure). Caller frees both strings
// with free(). job is a caller-chosen id usable with CTDBCancel. progressFn
// may be NULL.
//
//export CTDBVerify
func CTDBVerify(path *C.char, job C.int, progressFn C.CTDBProgressFunc, progressCtx unsafe.Pointer, errOut **C.char) *C.char {
	goPath := C.GoString(path)
	return runJob(job, errOut, func(ctx context.Context, _ func() string) error {
		cuePath, dirPath, err := classifyPath(goPath)
		if err != nil {
			return err
		}
		return cli.Verify(ctx, cli.VerifyOptions{
			CuePath:          cuePath,
			DirPath:          dirPath,
			Stride:           588 * 10 * 2,
			LastStride:       -1,
			Npar:             16,
			CalcParity:       true,
			QueryAR:          true,
			QueryCTDB:        true,
			SeparateDecoding: true,
			OnProgress:       progressCallback(progressFn, progressCtx),
		})
	})
}

// CTDBRepair repairs the rip at path using CTDB parity data, as "ctdbtools
// repair" does, except that the host encodes the repaired audio. The CUE sheet
// and repair log are written by the core. outputDir may be NULL for the CLI's
// default, a "_repaired" folder beside the rip. It blocks until done; call it
// off the main thread.
//
// Returns and errors as CTDBVerify. The host struct is copied.
//
//export CTDBRepair
func CTDBRepair(path *C.char, outputDir *C.char, job C.int, host *C.CTDBRepairHost, errOut **C.char) *C.char {
	goPath := C.GoString(path)
	outDir := ""
	if outputDir != nil {
		outDir = C.GoString(outputDir)
	}
	return runJob(job, errOut, func(ctx context.Context, report func() string) error {
		if host == nil {
			return errors.New("no repair host")
		}
		cuePath, dirPath, err := classifyPath(goPath)
		if err != nil {
			return err
		}
		if outDir == "" {
			// Same default as the CLI.
			if dirPath != "" {
				outDir = filepath.Join(dirPath, "_repaired")
			} else {
				outDir = filepath.Join(filepath.Dir(cuePath), "_repaired")
			}
		}
		h := &repairHost{c: *host, report: report}
		return cli.Repair(ctx, cli.RepairOptions{
			CuePath:    cuePath,
			DirPath:    dirPath,
			OutputDir:  outDir,
			Stride:     588 * 10 * 2,
			Npar:       8,
			HostWriter: h,
			Select:     h.choose,
			OnProgress: progressCallback(host.progress, host.context),
		})
	})
}

// CTDBCancel cancels the running or queued job with this id, if any.
//
//export CTDBCancel
func CTDBCancel(job C.int) {
	jobsMu.Lock()
	cancel := jobs[int(job)]
	jobsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func main() {}
