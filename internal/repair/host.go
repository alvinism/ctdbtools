package repair

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"ctdbtools/internal/parity"
	"ctdbtools/internal/toc"
)

// HostFile is one repaired audio file for a HostWriter to produce: the audio of
// SourcePath with Corrections applied, written to OutputPath.
type HostFile struct {
	Track      int    // 1-based track number; 0 for a single disc image
	SourcePath string // absolute path of the damaged source file
	OutputPath string // absolute path of the file to write
	Length     int64  // expected length of the file in stereo samples

	// Corrections for this file, sorted. Position is a 16-bit word index
	// counted from the start of this file (2 words per stereo sample).
	Corrections []parity.ErrorCorrection
}

// HostWriter writes repaired audio on behalf of a host application that has
// its own encoders (the XLD plugin), instead of the built-in WAV/FLAC writers.
type HostWriter interface {
	// Extension returns the extension of the files the host will write,
	// including the dot (".flac").
	Extension(ctx context.Context) (string, error)
	// WriteFiles writes every file, returning only when all are complete.
	WriteFiles(ctx context.Context, files []HostFile) error
}

// PlanHostFiles maps corrections (sorted, positions counted over the whole
// disc) onto the source files, one output file per source file, named as
// WriteOutputFiles names them. sources are the absolute source paths in disc
// order. It creates outputDir and fails if an output file already exists
// (unless opts.Force).
func PlanHostFiles(outputDir string, corrections []parity.ErrorCorrection, layout toc.Layout,
	opts RepairOptions, sources []string) ([]HostFile, error) {
	paths := plannedAudioPaths(outputDir, opts)
	if len(sources) == 0 || len(paths) == 0 {
		return nil, fmt.Errorf("no source audio files")
	}
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create output directory: %w", err)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil && !opts.Force {
			return nil, fmt.Errorf("output file already exists: %s", p)
		}
	}

	if !opts.IsSplitTrack {
		return []HostFile{{
			SourcePath:  sources[0],
			OutputPath:  paths[0],
			Length:      int64(layout.AudioLengthFrames()) * 588,
			Corrections: corrections,
		}}, nil
	}

	if len(sources) < layout.AudioTracks || len(paths) < layout.AudioTracks {
		return nil, fmt.Errorf("expected %d source files, found %d", layout.AudioTracks, len(sources))
	}
	files := make([]HostFile, layout.AudioTracks)
	start, ci := 0, 0
	for track := 1; track <= layout.AudioTracks; track++ {
		end := start + layout.TrackLengthFrames(track)*588
		cj := ci
		for cj < len(corrections) && corrections[cj].Position < end*2 {
			cj++
		}
		rel := make([]parity.ErrorCorrection, cj-ci)
		for k, c := range corrections[ci:cj] {
			rel[k] = parity.ErrorCorrection{Position: c.Position - start*2, Magnitude: c.Magnitude}
		}
		files[track-1] = HostFile{
			Track:       track,
			SourcePath:  sources[track-1],
			OutputPath:  paths[track-1],
			Length:      int64(end - start),
			Corrections: rel,
		}
		start, ci = end, cj
	}
	if ci < len(corrections) {
		return nil, fmt.Errorf("not all corrections were applied: %d remaining (last applied at position %d, next needed at %d)",
			len(corrections)-ci, start*2, corrections[ci].Position)
	}
	return files, nil
}

// plannedAudioPaths returns the audio files a repair writes into outputDir,
// in disc order, matching the names WriteOutputFiles puts in the CUE sheet.
func plannedAudioPaths(outputDir string, opts RepairOptions) []string {
	ext := opts.Format.Extension()
	if opts.IsSplitTrack {
		paths := make([]string, len(opts.SourceFiles))
		for i, src := range opts.SourceFiles {
			paths[i] = filepath.Join(outputDir, deriveOutputFilenameWithExt(src, i+1, ext))
		}
		return paths
	}
	return []string{filepath.Join(outputDir, outputBaseName(opts)+ext)}
}
