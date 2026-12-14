# quickdv

Containerized Dolby Vision transcoder for 4K UHD Blu-ray rips: converts
**DV Profile 7 → Profile 8.1** (preserving the RPU) with Intel Quick Sync on an
Intel Arc GPU. The whole app — an interactive TUI plus a headless mode, and
every runtime dependency — lives in one Docker image.

- **TUI** — browse a mounted media dir, auto-detect DV P7, pick pipeline and
  settings, watch a live progress bar.
- **Headless** — transcode one file and exit; this is what the end-to-end test
  drives.

## Pipelines

- **Dolby Vision P7 → P8.1** — converts DV Blu-ray rips to Profile 8.1 while
  keeping the Dolby Vision look; the RPU is preserved and audio is carried
  through untouched.
- **Plain HEVC re-encode** — re-encodes rips with hardware-accelerated Quick
  Sync, without any Dolby Vision processing; audio (and optionally subtitles)
  are copied over as-is. For non-DV sources, or to drop DV entirely.
- **Subtitle conversion** — pulls a PGS subtitle track out of a rip into a
  standalone `.sup` file and OCRs it into a companion `.srt` with PgsToSrt
  (English only; interactive mode only).

See `docs/SPEC.md` for the full details.

## Layout

- `Dockerfile` — multi-stage: static Go build of the TUI → debian:trixie
  runtime with the pinned QSV stack (BtbN ffmpeg, dovi_tool, mkvtoolnix,
  PgsToSrt + .NET 8 runtime + tesseract libs, oneVPL/iHD shared libs — all
  hash-verified).
- `deploy/` — `config.sh` (all the knobs), the `quickdv` host launcher, and
  `scripts/trim_60.sh` (cut a 60s test clip from a rip).
- `deploy.sh` — builds the image locally and ships it to the GPU host
  (`docker save | ssh docker load`); hash-gated, so re-runs are no-ops.
- `test/run_test.sh` — end-to-end test: deploy, run headless in the container,
  assert on the output (4K HEVC 10-bit, DV P8.1 flags).
- `tui/` — the TUI (Go): `internal/app` (screen state machine),
  `internal/host` (probe + pipeline), `internal/config` (settings).
- `docs/` — `SPEC.md` (requirements + pipeline), `TUI.md` (architecture +
  usage), `TEST_SPEC.md` (end-to-end test).

## Requirements

- An **Intel Arc GPU with Quick Sync Video (QSV)**, exposed on the host as a
  render node — `/dev/dri/renderD128` by default. If device access is denied,
  the calling user typically needs to be in the `render` group.
- **Docker or podman** on that machine; the container gets the GPU via
  `--device`.
- A **media directory** of DV Profile 7 rips, mounted at `/data` inside the
  container.

The image is self-contained — ffmpeg, dovi_tool, mkvtoolnix, PgsToSrt (with
its .NET runtime), and the QSV driver stack all ship inside it — so the host
needs nothing beyond a container runtime and a working GPU.

## Quick start

```sh
# 1. Point the scripts at your GPU host:
export HOST=<ssh-host>
export REMOTE_DIR=/path/to/media    # media dir on the host, mounted at /data

# 2. Build the image and ship it to the host:
./deploy.sh

# 3. On the host:
quickdv /path/to/media                        # interactive TUI
quickdv /path/to/media -run input.mkv         # headless: transcode one file
```

End-to-end test (needs a DV P7 sample at `$REMOTE_DIR/test.mkv`;
`deploy/scripts/trim_60.sh` makes one from a full rip):

```sh
./test/run_test.sh
```

The QSV render node defaults to `/dev/dri/renderD128` — override with `DEVICE`
to match your machine.

## Tests

```sh
cd tui && go test ./...
```

Unit tests cover config loading, ffprobe/subtitle parsing, and the TUI screen
state machine.

## Third-party

- **PgsToSrt** ([Tentacule/PgsToSrt](https://github.com/Tentacule/PgsToSrt),
  AGPL-3.0) — the PGS→SRT OCR behind the `subs` pipeline, bundled unmodified
  from its pinned GitHub release. Fine for personal use; if this image is ever
  distributed, it bundles an AGPL component (upstream source is public, so
  compliance = attribution + link to it). Its eng language data comes from the
  official [tesseract-ocr/tessdata](https://github.com/tesseract-ocr/tessdata)
  repo (Apache-2.0).
