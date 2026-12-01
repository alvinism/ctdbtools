# xld-plugin

Brings ctdbtools' CTDB verify / repair into [XLD](https://tmkk.undo.jp/xld/) as a plugin bundle.

Status: **verify and repair work; the rip-log block is not built yet.**
See [docs/INVESTIGATION.md](docs/INVESTIGATION.md) for how XLD plugins work and the design decisions.

## Layout

- `bridge/` — Go package built as a C archive; the C ABI over the ctdbtools core.
- `plugin/` — Objective-C bundle loaded by XLD; UI and glue to XLD's decoders.
- `scripts/` — test helper.
- `Makefile` — builds a universal (arm64 + x86_64) `build/XLDCTDBPlugin.bundle`.

## Build

Needs Go and the Xcode Command Line Tools (full Xcode is not required).

```bash
make            # build/XLDCTDBPlugin.bundle
make install    # copy into ~/Library/Application Support/XLD/PlugIns (restart XLD)
make uninstall
make check      # both architectures present, signed, and each loads outside XLD
make dist       # ../dist/XLDCTDBPlugin-macos-universal.zip, the release file
```

`scripts/build.sh` at the repo root builds the CLI binaries and, on a Mac, this
plugin too. CI builds and checks the plugin on every push and pull request, and
attaches the zip to the GitHub release on a version tag. The plugin takes its
version from the core (`internal/version`).

To install a released build, unzip it and move `XLDCTDBPlugin.bundle` into
`~/Library/Application Support/XLD/PlugIns`, then restart XLD.

## What it adds to XLD

- **File > Verify with CTDB** — verifies the CUE sheet or folder open in XLD's main window.
- **XLD > CTDB Verify…** (next to Log Checker…) — a window where you choose or drop a CUE
  file or folder. Both show the same report as `ctdbtools verify`.
- **Repair…** in that window — repairs the rip with CTDB parity data, as `ctdbtools repair`
  does. It asks where to save (default: a `_repaired` folder beside the rip). The repaired
  audio is encoded by XLD with the output format selected in XLD, which must be lossless;
  the originals are not changed.

Audio is decoded by XLD's own decoder plugins; ffmpeg is not needed.

Not supported yet: a single audio file with an embedded cue sheet, and discs in a drive.

## Testing

```bash
scripts/xld-autotest.sh <cue-or-folder>
REPAIR=<output-folder> scripts/xld-autotest.sh <cue-or-folder>
```

runs the built plugin in a throwaway copy of XLD (own bundle identifier and home
folder, so your real XLD settings are untouched) and prints the report. It should
match `ctdbtools verify --no-progress <path>` (or `repair --auto`) apart from the
date line. See the script header for more options.
