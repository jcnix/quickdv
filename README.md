# quickdv

Containerized Dolby Vision transcoder for 4K UHD Blu-ray rips: converts
**DV Profile 7 → Profile 8.1** (preserving the RPU) with Intel Quick Sync on an
Intel Arc GPU. The whole app — an interactive TUI plus a headless mode, and
every runtime dependency — lives in one Docker image.

- **TUI** — browse a mounted media dir, auto-detect DV P7, pick pipeline and
  settings, watch a live progress bar.
- **Headless** — transcode one file and exit; this is what the end-to-end test
  drives.

## Pipeline (DV P7 → P8.1)

dovi_tool extracts the RPU (converted to P8.1) → ffmpeg QSV re-encodes the
base layer to 10-bit HEVC → dovi_tool injects the RPU → mkvmerge muxes,
carrying audio (always copied) and the DV side-data through. See
`docs/SPEC.md` for the full requirements and rationale.

## Layout

- `Dockerfile` — multi-stage: static Go build of the TUI → debian:trixie
  runtime with the pinned QSV stack (BtbN ffmpeg, dovi_tool, mkvtoolnix,
  oneVPL/iHD shared libs — all sha256-verified).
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

- **Dev machine**: Go (tested with go1.27), Docker/podman, and SSH access to
  the GPU host.
- **GPU host**: Docker, an Intel Arc (QSV) render node you can pass via
  `--device`, and a media directory. The invoking user must be a member of the
  `render` group.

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
