# quickdv

A TUI for the DV/4K transcode pipeline. It is a single static Go binary that
runs **inside the `quickdv` container**, alongside `ffmpeg` / `dovi_tool` /
`mkvmerge`. It browses the mounted media dir (`/data`), probes the input with
ffprobe, auto-detects Dolby Vision P7, and runs the pipeline directly — no
shell scripts, no nested docker. Output streams live with a stage indicator
and a progress bar from ffmpeg's `-stats` lines.

The same binary has a headless `-run` mode (no TUI) that transcodes one file
and exits with its code; the pipeline test (`test/run_test.sh`) drives that.

## Architecture

```
host (GPU server)                        container (quickdv:local)
┌─────────────────────────┐             ┌──────────────────────────────────┐
│ quickdv  (launcher)      │  docker     │ quickdv  (the TUI)         │
│   └─ docker run -v M:/data  run  ───▶ │   ├─ ffmpeg   /usr/local/bin     │
│      --device renderD128             │   ├─ dovi_tool                   │
│                                     │   ├─ mkvmerge                    │
│   M = media dir ────────────────────┼──▶ /data                          │
└─────────────────────────┘           └──────────────────────────────────┘
```

- The image **is** the app: the binary + pinned QSV deps are baked in
  (`Dockerfile`, multi-stage: Go build → debian:trixie runtime).
- The host only needs Docker, the QSV render node, and the media path.
- One media dir is mounted at `/data`; the TUI browses it and writes output
  under it. Relative input/output paths resolve against `/data`.

## Build

Requires Go ≥ 1.26 (bubbletea v2; tested with go1.27) and a Docker daemon. The
image is built by `deploy.sh`; you can also build just the binary for local
dev/testing:

```sh
cd tui && go build -o /tmp/quickdv ./cmd/quickdv
cd tui && go test ./...
```

## Deploy to the host

From the dev machine (needs Docker + SSH to the host — see AGENTS.md):

```sh
./deploy.sh          # docker build → docker save | ssh docker load → scp launcher
```

It is hash-gated: it re-ships only when the `Dockerfile`, the `quickdv`
launcher, or the `tui/` source changed. `FORCE=1 ./deploy.sh` re-ships anyway.

This ships:

- the `quickdv:local` image (binary + deps), and
- the launcher to `$REMOTE_DIR/quickdv` (chmod +x).

## Usage

On the host, via the launcher:

```sh
quickdv /path/to/media                 # interactive: browse + transcode
quickdv /path/to/media -run movie.mkv  # headless: transcode one file, exit
quickdv /path/to/media -run movie.mkv -pipeline dv /path/to/media/out
```

Or, without the launcher, by hand:

```sh
docker run --rm -it --device /dev/dri/renderD128 \
  -v /path/to/media:/data quickdv:local
```

Launcher env: `MEDIA` (default media dir), `DEVICE` (default
`/dev/dri/renderD128` — adjust to your machine), `IMAGE` (default `quickdv:local`).

### TUI flags / settings

Interactive flow:

1. **Input** — browse the `*.mkv` files under the media dir (excluding
   `transcoded/`) or type any path (relative paths resolve against the media
   dir).
2. **Pipeline** — the input is ffprobed (the same DV check `test/run_test.sh`
   uses). DV P7 → preselects `dv`; anything else → `4k`. The third option,
   `subs`, extracts one PGS subtitle track to a `.sup` + OCR'd `.srt`. Move
   with ↑↓/←→.
3. **Settings** — for `dv`/`4k`: `preset`, `global_quality`, `encoder`,
   `output dir`, `subs` (pre-filled from the built-in defaults; a cleared
   field falls back to the default, and an empty output dir means "next to
   the input"). `subs` is `copy` or `drop` (default `drop`) — whether the
   input's subtitle tracks are carried into the output MKV; any other value
   blocks the run with an error. Choosing the `subs` pipeline skips this
   screen and goes straight to the track picker
   instead.
4. **PGS track picker** (`subs` only) — lists the input's PGS subtitle
   tracks (`hdmv_pgs_subtitle`) as `PGS [lang] Title`; text subtitle tracks
   are not listed. Pick one with ↑↓, enter to extract. The output is written
   next to the input as `{title}.sup` (stream-copied, no re-encode) plus an
   OCR'd `.srt` (English tracks only — any other language fails the run).
5. **Run** — runs the pipeline in-process: for `dv` it is
   RPU-extract → encode → RPU-inject → mux (4 stages); for `4k` a single
   encode+copy; for `subs` a stream-copy extract followed by PgsToSrt OCR (no
   progress bar, since there is no encode). A progress bar tracks the ffmpeg
   `-stats` lines during the encode step of `dv`/`4k`. `q` cancels by killing
   the active child's process group.
6. **Result** — done / skipped (output already exists) / failed / cancelled,
   with the tail of the log.

The binary also accepts env-driven overrides (`MEDIA_DIR`, `DEVICE`,
`ENCODER`, `PRESET`, `GLOBAL_QUALITY`, `OUT_DIR`, `SUBS`) and CLI flags
(`-media`, `-device`, `-encoder`, `-preset`, `-global_quality`, `-subs`) for
headless runs.

## Headless mode

```sh
quickdv -run <input> [outdir] [-pipeline dv|4k] [-subs copy|drop]
```

Transcodes one file, streams the log to stdout, and exits with the pipeline's
code (0 on success or skip). Auto-detects the pipeline when `-pipeline` is
omitted. Subtitle tracks are dropped by default; `-subs copy` (or the `SUBS`
env) carries them into the output MKV. This is what `test/run_test.sh` runs
inside the container. `subs` is TUI-only and is rejected here (it needs a PGS
track selection).

## Requirements

- **Host**: Docker, the QSV render node (`/dev/dri/renderD128`), and the
  media path. That's all — the deps live in the image.
- **Dev machine**: Go (to build/test the binary) and Docker (to build the
  image via `deploy.sh`).

## Notes

- The TUI owns the pipeline end to end: path resolution, the skip check,
  atomic publish (encode to `.tmp`, rename on success), and stage/progress
  reporting. There are no shell scripts in the loop.
- `deploy/scripts/trim_60.sh` remains a standalone host utility (stream-copy
  the first 60s of a clip); it is not part of the TUI pipeline.
- Unit tests cover config loading, log/stage parsing, file listing, PGS
  subtitle track parsing, and the screen state machine:
  `cd tui && go test ./...`.
