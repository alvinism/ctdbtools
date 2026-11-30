package repair

import (
	"fmt"
	"strings"

	"ctdbtools/internal/accuraterip"
	"ctdbtools/internal/network"
	"ctdbtools/internal/toc"
)

// EntryTrackMatch records which tracks of the local rip already match a CTDB
// entry's per-track CRCs.
type EntryTrackMatch struct {
	Entry  *network.CTDBEntry
	Tracks []bool // index track-1; true if local track CRC equals the entry's
}

// MatchEntryTracks reports, for each track, whether the local rip matches
// entry's track CRC. hintOffset is tried first (the offset found by parity
// analysis or disc CRC, in the same convention as DiscCTDBCRC); tracks that
// don't match there are searched over the CTDB offset window (±stride/2).
func MatchEntryTracks(proc *accuraterip.Processor, entry *network.CTDBEntry, layout toc.Layout, hintOffset int) EntryTrackMatch {
	m := EntryTrackMatch{Entry: entry, Tracks: make([]bool, layout.AudioTracks)}
	if len(entry.TrackCRCs) != layout.AudioTracks || entry.Stride <= 0 {
		return m
	}
	stride := entry.Stride
	laststride := entryLastStride(layout, stride)
	half := stride / 2
	for track := 1; track <= layout.AudioTracks; track++ {
		want := entry.TrackCRCs[track-1]
		if proc.TrackCTDBCRC(track, hintOffset, stride, laststride) == want {
			m.Tracks[track-1] = true
			continue
		}
		for off := 1 - half; off < half; off++ {
			if off != hintOffset && proc.TrackCTDBCRC(track, off, stride, laststride) == want {
				m.Tracks[track-1] = true
				break
			}
		}
	}
	return m
}

// HintOffset returns the best known offset for the entry at index in the CTDB
// response: the candidate's offset when parity analysis ran, otherwise the
// offset at which the disc CRC matches (0 if none does).
func HintOffset(proc *accuraterip.Processor, entry *network.CTDBEntry, index int, layout toc.Layout, candidates []*RepairCandidate) int {
	for _, c := range candidates {
		if c.Index == index {
			return c.Offset
		}
	}
	if entry.Stride <= 0 {
		return 0
	}
	return findOffsetByCRC(proc, entry.CRC32, entry.Stride, entryLastStride(layout, entry.Stride))
}

// ConflictingTracks returns the tracks (1-based) that repairing with sel would
// modify even though the local rip already matches a CTDB entry with higher
// confidence than sel. Repairing those tracks would turn audio that a larger
// group of submitters agrees on into a minority variant.
func ConflictingTracks(sel *RepairCandidate, matches []EntryTrackMatch) []int {
	var out []int
	for t, n := range sel.TrackErrors {
		if n == 0 {
			continue
		}
		for _, m := range matches {
			if m.Entry.Confidence > sel.Entry.Confidence && t < len(m.Tracks) && m.Tracks[t] {
				out = append(out, t+1)
				break
			}
		}
	}
	return out
}

// SelectAuto chooses a repair candidate without user input.
//
// Rules:
//  1. If any entry matches perfectly, return it (nothing to repair).
//  2. Otherwise only the highest-confidence entry is eligible. If it cannot be
//     analysed or repaired, refuse rather than silently fall back to a
//     lower-confidence entry, which may describe a different (minority)
//     variant of the disc and "repair" correct audio into it.
//  3. Refuse if the repair would modify tracks that already match an entry
//     with higher confidence than the chosen one.
//
// The error message is meant to be shown to the user as-is.
func SelectAuto(candidates []*RepairCandidate, matches []EntryTrackMatch) (*RepairCandidate, error) {
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no CTDB entries with parity data")
	}
	for _, c := range candidates {
		if c.CanRepair && c.ErrorCount == 0 {
			return c, nil
		}
	}

	top := candidates[0]
	for _, c := range candidates[1:] {
		if c.Entry.Confidence > top.Entry.Confidence {
			top = c
		}
	}
	// Among equally top-confidence entries, prefer a repairable one.
	if !top.CanRepair {
		for _, c := range candidates {
			if c.Entry.Confidence == top.Entry.Confidence && c.CanRepair {
				top = c
				break
			}
		}
	}

	if !top.CanRepair {
		msg := fmt.Sprintf("highest-confidence entry #%d (confidence %d) cannot be used for repair: %s",
			top.Number, top.Entry.Confidence, top.UnrepairableReason())
		var alt []string
		for _, c := range candidates {
			if c != top && c.CanRepair {
				alt = append(alt, fmt.Sprintf("#%d (confidence %d)", c.Number, c.Entry.Confidence))
			}
		}
		if len(alt) > 0 {
			msg += fmt.Sprintf("; not auto-selecting lower-confidence %s, which may be a different variant of this disc. Run without --auto to choose one explicitly",
				strings.Join(alt, ", "))
		}
		return nil, fmt.Errorf("%s", msg)
	}

	if conflicts := ConflictingTracks(top, matches); len(conflicts) > 0 {
		return nil, fmt.Errorf("entry #%d (confidence %d) would modify track(s) %s, which already match a higher-confidence CTDB entry; refusing to auto-repair",
			top.Number, top.Entry.Confidence, formatTrackList(conflicts))
	}
	return top, nil
}

// UnrepairableReason describes why a candidate cannot be repaired.
func (c *RepairCandidate) UnrepairableReason() string {
	if c.Reason != "" {
		return c.Reason
	}
	return "errors cannot be corrected"
}

func formatTrackList(tracks []int) string {
	s := make([]string, len(tracks))
	for i, t := range tracks {
		s[i] = fmt.Sprintf("%d", t)
	}
	return strings.Join(s, ", ")
}

// entryLastStride returns the CTDB last-stride length for a given stride.
func entryLastStride(layout toc.Layout, stride int) int {
	finalSampleCount := layout.AudioLengthFrames() * 588
	pregap := 0
	if len(layout.Tracks) > 0 {
		pregap = layout.Tracks[0].Pregap * 588
	}
	return stride + ((finalSampleCount-pregap)*2)%stride
}
