# Test Spec: 4K UHD DV Transcoder (P7 $\to$ P8.1)

How we iterate on the DV transcode pipeline against the remote GPU server. The
pipeline lives in the TUI (`tui/internal/host/pipeline.go`) and runs headlessly
inside the `quickdv` container.

## Purpose
Fast feedback loop for Dolby Vision Profile 7 to 8.1 transcoding. One command deploys, runs, and performs automated assertions on the output.

## Host
- Configured via `HOST` (SSH target) and `REMOTE_DIR` (the media dir on the host, mounted as `/data` in the container) — see `deploy/config.sh`; both are required.
- GPU: an Intel QSV device (reference: Intel Arc A380), render node `/dev/dri/renderD128` (passed into the container via `--device`; adjust to your machine).
- The pipeline + all runtime deps (BtbN QSV ffmpeg, dovi_tool, mkvtoolnix) are baked into the `quickdv:local` image built from the repo-root `Dockerfile`. The host needs only Docker and the QSV render node, so `deploy.sh` builds on the dev machine and ships via `docker save | ssh docker load`, plus a `quickdv` launcher.

## Test input
- Default: `$REMOTE_DIR/test.mkv` — a 60-second trim of a real DV P7 rip. Bring your own sample; `deploy/scripts/trim_60.sh` stream-copies the first 60s of a rip.
- **Requirement**: Must be Dolby Vision Profile 7 (HEVC BL+EL).
- `INPUT_FILE` overrides the input. Relative paths resolve against the deploy dir
  (`REMOTE_DIR`, mounted at `/data` in the container); absolute paths may point
  anywhere on the host — the parent directory of such a file is additionally
  mounted at `/input`, so the script runs against `/input/<basename>`.

## Workflow
1. Edit the pipeline locally in `tui/internal/host/pipeline.go`
2. `./test/run_test.sh` — deploys (builds the image + ships it to the host, hash-gated), pre-checks the input, cleans stale output, runs the TUI headless inside the container (`quickdv:local -run -pipeline dv …`), and prints a PASS/FAIL summary.
   - `SKIP_DEPLOY=1 ./test/run_test.sh` skips the deploy step.
3. Check the summary for any failed assertions.
4. Monitor ffmpeg `-stats` for encode performance (~5–6x realtime for the 60s sample).

## Check list (Automated)
- **Output location**: Output is `{title}-{resolution}-{codec}.mkv` in `transcoded/`; located by globbing `transcoded/*.mkv` (single newest file) rather than asserting a specific title.
- **Pre-check**: Input is verified as DV P7 (`profile: 7`, `el flag: 1`).
- **Video Stream**:
  - Codec `hevc`, 3840x2160.
  - 10-bit `pix_fmt` (`p010le`; ffmpeg 9+ prints the renamed alias `yuv420p10le` for the same format — the runner accepts both).
- **Dolby Vision**:
  - Config record shows `profile: 8` and `el flag: 0` (Profile 8.1).
  - `rpu flag: 1`, `bl flag: 1`, `compatibility id: 1`.

## Known caveats
- The DV pipeline writes temporary files (`rpu_p81.bin`, `sdr_base.hevc`, `dv_base.hevc`) to a temp dir in the container's `/tmp`; `--rm` removes them on exit, so a manual interruption leaves nothing behind on the host.
- Audio is always copied, never transcoded.
- `test.mkv` has keyframe-snapped trim points — small duration/bitrate wobbles are expected.
