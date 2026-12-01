package repair

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ctdbtools/internal/audio"
	"ctdbtools/internal/ingest"
	"ctdbtools/internal/network"
	"ctdbtools/internal/toc"
)

// TestSingleImageAudioNameMatchesCue: a single-image repair must write its
// audio under the name the output CUE sheet refers to. The audio used to be
// written as "album.<ext>" even when the CUE sheet, named after the original
// one, pointed at "<cue name>.<ext>".
func TestSingleImageAudioNameMatchesCue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cueName string // original CUE sheet; "" for none
		want    string // expected base name of the outputs
	}{
		{"named cue", "My Disc.cue", "My Disc"},
		{"cue named album", "album.cue", "album"},
		{"no cue", "", "album"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inDir, outDir := t.TempDir(), t.TempDir()
			layout := toc.Layout{FirstAudio: 1, AudioTracks: 1, Leadout: 4,
				Tracks: []toc.Track{{Start: 0, Length: 4, IsAudio: true}}}
			cache := ingest.NewSampleCache(4 * 588)
			cache.Write(make([]uint32, 4*588))

			opts := RepairOptions{SampleCache: cache, Format: audio.FormatWAV}
			if tc.cueName != "" {
				opts.OriginalCuePath = filepath.Join(inDir, tc.cueName)
				cue := "FILE \"image.wav\" WAVE\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"
				if err := os.WriteFile(opts.OriginalCuePath, []byte(cue), 0644); err != nil {
					t.Fatal(err)
				}
			}

			written, err := ApplyCorrections(context.Background(), inDir, outDir, nil, layout, opts, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantAudio := filepath.Join(outDir, tc.want+".wav")
			if len(written) != 1 || written[0] != wantAudio {
				t.Fatalf("audio written to %v, want %s", written, wantAudio)
			}
			if _, err := os.Stat(wantAudio); err != nil {
				t.Fatalf("audio file missing: %v", err)
			}

			files, err := WriteOutputFiles(outDir, &RepairResult{Entry: &network.CTDBEntry{}}, layout, opts)
			if err != nil {
				t.Fatal(err)
			}
			if files.AudioPath != wantAudio {
				t.Errorf("reported audio path %s, want %s", files.AudioPath, wantAudio)
			}
			cue, err := os.ReadFile(files.CUEPath)
			if err != nil {
				t.Fatal(err)
			}
			if ref := `FILE "` + tc.want + `.wav"`; !strings.Contains(string(cue), ref) {
				t.Errorf("output CUE sheet does not refer to the audio file (%s):\n%s", ref, cue)
			}
		})
	}
}
