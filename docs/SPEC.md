# Spec: 4K UHD Blu-ray Rip Transcoding Script

Living document — requirements get added here as decisions are made.

## Purpose
Transcode a 4K UHD Blu-ray rip to a smaller file **and convert Dolby Vision Profile 7 → Profile 8.1**, using hardware acceleration from the Intel Arc A380.

- DV Profile 7 = 12-bit HDR HEVC base layer + DV RPU (no SDR base layer)
- DV Profile 8.1 = 10-bit SDR HEVC base layer + DV RPU
- The Dolby Vision RPU must be preserved into the output (this is not a "drop DV → HDR10" job)
- Target is 8.1 (not 8.0): dovi_tool's RPU conversion natively targets 8.1/8.4, and 8.1's 10-bit SDR base is the most broadly compatible

## Hardware / Environment
- Runs on a remote GPU server (an Intel Arc A380 in the reference setup)
- All video encoding MUST run on the A380 via Intel Quick Sync (QSV) — software encoding is not acceptable
- The whole app lives in one Docker image `quickdv:local`, built from the repo-root `Dockerfile` (multi-stage: static Go build of the TUI → debian:trixie runtime with the pinned QSV deps: BtbN ffmpeg, dovi_tool, mkvtoolnix + the oneVPL/iHD shared libs, all sha256-verified). Base is debian:trixie, so the QSV userspace stack matches the proven bare-metal setup.
- The TUI binary and every runtime dep are baked into the image; there are no shell scripts in the loop. `deploy.sh` builds the image on the dev machine and ships it with `docker save | ssh docker load` (the host needs only Docker and the QSV render node), plus a small `quickdv` launcher. The media dir is mounted at `/data` at run time, so media-path changes never require a rebuild.
- Automated end-to-end test: `./test/run_test.sh` (deploy, then run the TUI headless — `quickdv:local -run …` — inside the container and assert on the output). See `docs/TEST_SPEC.md`.
- Ad-hoc single-file transcode: `quickdv -run <input.mkv> [output_dir]`, run **on the GPU host** (headless mode of the container; no TTY). Needs a deploy to have run first.

## Inputs
- MKV files only (no m2ts, no ISO/BDMV)
- 4K UHD Blu-ray rips, **Dolby Vision Profile 7** (12-bit HEVC base layer + DV RPU)
- Invoked per file: one input file name passed as an argument, no directory looping/batch mode

## Outputs
- MKV container, **Dolby Vision Profile 8.1** (10-bit SDR HEVC base layer + DV RPU)
- The DV RPU from the source must be carried into the output, converted to Profile 8.1 format
- Output written to a separate output directory (optional argument, defaults to `transcoded/`)
- Output filename follows the template `{title}-{resolution}-{codec}.mkv`, where `{title}` is the input's container title (sanitized: `/` → space, whitespace collapsed/trimmed), falling back to the input's basename when no title tag is present. `{resolution}` is a short label (e.g., `4KUHD`, `1080p`), and `{codec}` is the video codec name (e.g., `hevc`).
- Skip if an output file already exists (safe to re-run)

## Video
- Transcode (lossy) for smaller files
- QSV encoder, **HEVC only** (Profile 8.1 requires an HEVC base layer — the earlier "H.264 as an option" is incompatible with the DV goal)
- Base layer is 10-bit SDR
- Quality-based mode (`-global_quality`), no bitrate cap
- Source is 4K UHD

## Audio
- ALWAYS copy, never transcode — keep highest quality
- All audio tracks kept, including surround/Atmos (TrueHD, DTS-HD MA, E-AC3, etc.)

## Subtitles
- Dropped from the output by default
- Per-run opt-in to keep them (stream-copied, never transcoded): the TUI `subs` settings field, `-subs copy` (headless), or the `SUBS=copy` env var — all take `copy` or `drop` (default `drop`)
- Implemented: extract a chosen PGS subtitle track to a standalone `{title}.sup` (the `subs` pipeline, TUI-only)

## Proposed pipeline (P7 → P8.1)

Division of labor: **ffmpeg+QSV does all video work; dovi_tool only touches DV metadata / bitstream placement** (it does not re-encode video).

1. **RPU out + convert** — `dovi_tool -m 2 extract-rpu input.mkv -o rpu_p81.bin`
   - dovi_tool reads MKV directly; mode 2 = convert the P7 RPU to Profile 8.1 (removes the P7 FEL luma/chroma mapping). Mode 2 chosen over mode 5 (preserves mapping).
2. **Decode + re-encode** — ffmpeg with QSV (A380)
   - QSV-decode the 12-bit HDR base
   - Re-encode to 10-bit HEVC with `hevc_qsv` (bit depth 12 → 10); emit raw HEVC bitstream
   - No explicit PQ → SDR tone-map filter is applied — intentionally omitted (see Resolved issues)
3. **RPU in** — `dovi_tool inject-rpu -i sdr_base.hevc --rpu-in rpu_p81.bin -o dv_base.hevc`
4. **Mux** — mkvmerge: `mkvmerge --output "$out" --title "$base" "$TMP_DV" --no-video --no-attachments "$INPUT"`. `ffmpeg` was used originally but dropped/failed to preserve the DV RPU when wrapping raw HEVC; `mkvmerge` carries it through. Subtitle tracks are dropped by default (`--no-subtitles`); kept with `subs = copy`.

## Known caveats (from user decisions)
- Some players can't decode TrueHD/DTS-HD MA — accepted, target is player stacks that do (Plex/Jellyfin/Kodi)

## Open questions
- Verify the output plays back correctly as DV 8.1 on a target device (re-encoded base + converted RPU is the accepted community approach, but must confirm visually).

## Resolved issues
- QSV device creation failed with `MFX_ERR_DEVICE_FAILED`: the render node is owned by group `render` — the invoking user must be a member of it.
- `Invalid FrameType:0` / frame submission error: missing server-side dependencies for the QSV stack — installed on the host, resolved.
- Final mux moved from `ffmpeg` to `mkvmerge`: `ffmpeg` dropped/failed to preserve the DV RPU when wrapping raw HEVC; `mkvmerge` carries it through.
- Tone-mapping (PQ → SDR) intentionally omitted: the base layer is re-encoded 12 → 10-bit via QSV with no explicit tone-map filter.
- `dovi_tool` availability on the host: installed and working (the end-to-end test runs).
