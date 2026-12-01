# XLD plugin investigation

Date: 2026-12-01. Sources: XLD source (SourceForge SVN `https://svn.code.sf.net/p/xld/code/trunk`, r652),
the installed XLD 20250302 (build 157.2), and the plugins installed on this machine.

## 1. How XLD plugins work

A plugin is a Cocoa loadable bundle (`*.bundle`, Mach-O `MH_BUNDLE`) with an
`NSPrincipalClass` in its `Info.plist`.

**Discovery** (`XLD/XLDPluginManager.m`):

- Scans `~/Library/Application Support/XLD/PlugIns` (user) and `XLD.app/Contents/PlugIns` (built in).
- Skips bundles without `NSPrincipalClass` or without a slice for the running architecture.
- A user bundle overrides a built-in one with the same principal class name.
- XLD strips the quarantine attribute from user bundles itself.

**Loading** (`XLD/XLDecoderCenter.m`, `XLD/XLDController.m` `-init`): XLD calls
`-[NSBundle load]` on *every* discovered bundle, then checks what the principal class is:

| Kind | How XLD recognises it | What it does |
| --- | --- | --- |
| Decoder | conforms to `@protocol XLDDecoder` | input format (open, decode to `int` buffer, seek, metadata, embedded cue) |
| Output | conforms to `@protocol XLDOutput` | encoder shown in the format list, with a prefs pane; creates `XLDOutputTask`s |
| Log checker | a class literally named `XLDLogChecker` exists | XLD adds "Log Checker…" to the app menu; also signs rip logs |
| Updater | hard-coded `XLDSparkleUpdater.bundle` | Sparkle |

**There is no generic "tool" plugin API.** Only decoders and outputs are real
extension points; the log checker and updater are special-cased by name. Nothing
in XLD mentions CTDB or CUETools.

**But** because every bundle is loaded unconditionally, a bundle that is neither
decoder nor output still gets its code into the XLD process. From `+load` it can
wait for `NSApplicationDidFinishLaunchingNotification`, add its own menu items,
and talk to XLD's objects (`[NSApp delegate]` is the `XLDController`). This is
the route for a CTDB plugin. It relies on XLD internals, not a published API,
so it can break on an XLD update — though XLD changes slowly (2 commits in 2025).

Other facts that matter:

- XLD is ad-hoc signed with no hardened runtime, so there is no library
  validation: an ad-hoc signed third-party bundle loads fine.
- XLD ships as arm64 + x86_64 (+ legacy i386/ppc). The plugin should be universal arm64 + x86_64.
- XLD is manual-retain-release Objective-C; a plugin can use ARC independently.
- XLD has a command line mode that loads plugins too, with no `NSApp`.
- No license file is present in the XLD source tree. We only need protocol /
  method names at runtime, not XLD code, but check before copying headers.

## 2. What XLD exposes that we need

From `XLDController` → `-discView` → `-cueParser` (`XLDCueParser`), for the disc or cue sheet currently open:

- `-trackList` — `XLDTrack` objects: `-index`, `-frames` (in samples; `-1` = to end), `-gap`, metadata.
- `-totalFrames`, `-fileToDecode`, `-cueMode` (single file / raw / multi-file), `-discLayout`.
- `-accurateRipData` — XLD's own AccurateRip result.

Decoding: `XLDecoderCenter -preferredDecoderForFile:` (or `XLDMultipleFileWrappedDecoder`
/ `XLDRawDecoder` depending on `cueMode`), then `-decodeToBuffer:frames:` in a loop.
`XLDController -checkAccurateRip:` and `XLDAccurateRipChecker -check` are a complete
worked example of "decode the open disc image and hash it" — the CTDB verify
action is the same loop feeding a different hasher.

So inside XLD, **XLD does the decoding** (every format XLD supports, no ffmpeg
dependency) and ctdbtools only consumes PCM.

## 3. Getting the Go core into the plugin

Two options:

1. **Link the Go core in-process** as a C archive (`go build -buildmode=c-archive`)
   behind a small C ABI. One self-contained bundle, PCM passed by pointer.
2. **Ship the `ctdbtools` binary inside the bundle** and run it with `NSTask`.
   Simpler and crash-isolated, but ctdbtools would decode the files itself (needs
   ffmpeg, ignores XLD's decoders) unless a raw-PCM-on-stdin mode is added.

Recommendation: **option 1.** The core already has the right seam —
`ingest.ProcessPCM(ctx, io.Reader, layout, …)` and `ingest.NewSamplePipe(read func([]uint32))`
take PCM from any source.

Constraint: the bridge imports `ctdbtools/internal/...`, which Go only allows
from inside the `ctdbtools` module. That is why this sub-project is a folder in
this repo rather than a separate repo. Splitting it out later would require
moving the needed packages out of `internal/` or publishing a C library from
this repo.

Caveats of an embedded Go runtime: it cannot be unloaded (fine, XLD never
unloads plugins), it installs its own signal handlers, and it adds ~4 MB.

## 4. Decisions (2026-12-01)

1. Keep the core in Go, exposed to the plugin through a C interface (no rewrite).
2. Repair output goes through XLD's own format settings / encoders.
3. A CTDB block in the rip log is wanted, strictly opt-in (off by default), built last.
4. Submitting rips to CTDB is out of scope for now.
5. The "open disc" entry point is a File menu item; no context menu in the disc view.
6. A dedicated window (like Log Checker) takes a chosen or dropped CUE file / folder.

## 5. Status

**Verify: built.** Both entry points run the same path-based verify as the CLI,
with XLD's decoders swapped in for ffmpeg (`ingest.SetExternalDecoder`), so the
report is the CLI's report. Checked on six sample rips (single-image and
split-track, with and without a CUE sheet): identical to `ctdbtools verify`
apart from the date line.

Rule: the plugin accepts what the CLI accepts and prints what the CLI prints.
Also checked against the CLI: 16-bit audio padded to 24-bit is accepted with the
same result (effective width is measured on the first two seconds, as the CLI
does); true 24-bit and non-44.1 kHz files are refused with the same message.
Run on arm64 and, under Rosetta, x86_64. Cancel works.

Known differences from the CLI:

- Mono (or any non-stereo) files are refused. The CLI lets ffmpeg mix them to
  stereo, which changes the samples; that mix is not reproduced here.
- Which formats can be read depends on XLD's decoders instead of ffmpeg.

Beyond the CLI (it does not do these either):

- A single audio file with an embedded cue sheet, a raw image, or a disc in a
  drive is refused with a message. Supporting these means building the TOC from
  XLD's track list instead of from a path.
- The report is plain text. A per-track table needs the core to return
  structured results instead of printing.

Not exercised by hand in the real XLD: clicking the menu items, drag and drop,
and the Choose… panel (the automated test drives the same code paths).

**Repair: built.** The window's Repair… button runs the CLI's repair, with
two parts handed to the plugin: choosing among several CTDB entries (a dialog
instead of the stdin prompt) and writing the audio (`repair.HostWriter`).

How the audio is written: each damaged source file becomes one ordinary XLD
conversion task. The task's decoder is `XLDCTDBRepairDecoder`, which reads the
source through XLD's real decoder and XORs the CTDB corrections into the
samples as they pass. The encoder, its settings, tagging and cover-art
embedding are whatever is selected in XLD. The core then writes the CUE sheet
and `ctdbtools_repair.log` as the CLI does. Output goes to a `_repaired` folder
beside the rip, and existing output is refused, as in the CLI without `--force`.

Checked against `ctdbtools repair --auto` on three damaged rips (a corrupted
single image, and split-track rips with 5 and 8095 bad samples): decoded audio
bit-identical in every file, CUE sheet identical, log identical apart from the
date. Also run with WAV output and under Rosetta.

Differences from the CLI:

- Output format is XLD's selected format, not `--format`. It must be one known
  to be lossless (WAV, AIFF, raw PCM, Wave64, FLAC, Apple Lossless, WavPack in
  lossless mode) with no sample-rate or 8-bit conversion; anything else is
  refused before the rip is read.
- The destination is asked for, defaulting to the CLI's `_repaired` folder.
- XLD's "several formats at once" output setting is refused with a message.
- A source file shorter than its track in the layout is refused before writing.

Not exercised by hand: the Repair… button, the confirmation and entry-choice
dialogs, and Cancel during writing (the automated test skips the dialogs).

**Rip-log block: not started.** Needs method replacement around
`-[XLDCDDAResult logStr]` / `+[XLDLogChecker appendSignature:]`. To settle
first: whether a block added before signing still validates, and where the
audio comes from during a rip. Must fall back to XLD's unmodified log on any
error or network timeout.
