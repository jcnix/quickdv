# Spec: 4K UHD Blu-ray Rip Transcoding Script

Living document — requirements get added here as decisions are made.

## Purpose
Transcode 4K UHD Blu-ray rips to smaller files using hardware acceleration from the Intel Arc GPU (QSV), across three pipelines (see `## Pipelines`): **`dv`** — the flagship, converting Dolby Vision Profile 7 → Profile 8.1 while preserving the RPU — plus plain HEVC re-encode (`4k`) and PGS subtitle extraction + OCR (`subs`).

The DV conversion exists because:
- DV Profile 7 = 12-bit HDR HEVC base layer + DV RPU (no SDR base layer)
- DV Profile 8.1 = 10-bit SDR HEVC base layer + DV RPU
- The Dolby Vision RPU must be preserved into the output (this is not a "drop DV → HDR10" job)
- Target is 8.1 (not 8.0): dovi_tool's RPU conversion natively targets 8.1/8.4, and 8.1's 10-bit SDR base is the most broadly compatible

## Hardware / Environment
- Runs on a remote GPU server (an Intel Arc A380 in the reference setup)
- All video encoding MUST run on the A380 via Intel Quick Sync (QSV) — software encoding is not acceptable
- The whole app lives in one Docker image `quickdv:local`, built from the repo-root `Dockerfile` (multi-stage: static Go build of the TUI → debian:trixie runtime with the pinned deps: BtbN ffmpeg, dovi_tool, mkvtoolnix, PgsToSrt + .NET 8 runtime + libtesseract/libleptonica, plus the oneVPL/iHD shared libs — all hash-verified). Base is debian:trixie, so the QSV userspace stack matches the proven bare-metal setup.
- The TUI binary and every runtime dep are baked into the image; there are no shell scripts in the loop. `deploy.sh` builds the image on the dev machine and ships it with `docker save | ssh docker load` (the host needs only Docker and the QSV render node), plus a small `quickdv` launcher. The media dir is mounted at `/data` at run time, so media-path changes never require a rebuild.
- Automated end-to-end test: `./test/run_test.sh` (deploy, then run the TUI headless — `quickdv:local -run …` — inside the container and assert on the output). See `docs/TEST_SPEC.md`.
- Ad-hoc single-file transcode: `quickdv -run <input.mkv> [output_dir] [-pipeline dv|4k]`, run **on the GPU host** (headless mode of the container; no TTY). Needs a deploy to have run first.

## Inputs
- MKV files only (no m2ts, no ISO/BDMV)
- Primary target: 4K UHD Blu-ray rips with **Dolby Vision Profile 7** (12-bit HEVC base layer + DV RPU); non-DV sources go through the `4k` pipeline, and PGS tracks can be pulled out with `subs`
- Headless mode is invoked per file: one input filename passed as an argument, no directory looping/batch mode; the TUI browses the mounted media dir instead

## Outputs
- **dv**: MKV container, **Dolby Vision Profile 8.1** (10-bit SDR HEVC base layer + DV RPU); the source's RPU is carried into the output, converted to Profile 8.1 format
- **4k**: MKV container with re-encoded video and stream-copied audio (plus subtitle tracks when `subs = copy`)
- **subs**: a standalone `{title}.sup` plus an OCR'd SRT (PgsToSrt) next to it, named `{transcode-name}.{lang}.srt` — the dv/4k output base (`{title}-{res}-hevc`) with a language suffix, e.g. `Dune.2021-4KUHD-hevc.eng.srt`
- Output directory: the TUI has an out-dir settings field seeded from `OUT_DIR` (default `/data/transcoded`); headless takes an optional `[outdir]` positional argument. An empty out dir means "next to the input" for both
- Filename (dv/4k) follows the template `{title}-{resolution}-{codec}.mkv`, where `{title}` is the input's container title (sanitized: `/` → space, whitespace collapsed/trimmed), falling back to the input's basename when no title tag is present. `{resolution}` is a short label derived from the source height (`4KUHD`, `1080p`, …); `{codec}` is always `hevc` for dv and derived from the encoder for 4k (`hevc_qsv` → `hevc`)
- Skip when the pipeline's output(s) already exist non-empty (safe to re-run). The `subs` pipeline counts both files, so a failed OCR re-runs instead of being masked by an old `.sup`. Intermediates for dv/4k are built under `{outdir}/.cache/` and renamed into place on success

## Video
- Transcode (lossy) for smaller files; all encoding runs on QSV — software encoding is not acceptable
- **dv**: forced `hevc_qsv`, base layer re-encoded to 10-bit (Profile 8.1 requires an HEVC base layer — the earlier "H.264 as an option" is incompatible with the DV goal)
- **4k**: encoder configurable (`ENCODER` / `-encoder`, default `hevc_qsv`)
- Quality-based mode for both: `-preset` (default `veryslow`) + `-global_quality` (default 22) with `-look_ahead 1`, no bitrate cap
- Hardware *decode* is only enabled for codecs the QSV decoders handle reliably (hevc/h264/mpeg2video); anything else — VC-1 on 1080p discs being the classic case — falls back to ffmpeg's software decoder, which still feeds frames to the QSV encoder

## Audio
- ALWAYS copy, never transcode — keep highest quality
- All audio tracks kept, including surround/Atmos (TrueHD, DTS-HD MA, E-AC3, etc.)

## Subtitles
- Dropped from the output by default
- Per-run opt-in to keep them (stream-copied, never transcoded): the TUI `subs` settings field, `-subs copy` (headless), or the `SUBS=copy` env var — all take `copy` or `drop` (default `drop`)
- Implemented: extract a chosen PGS subtitle track to a standalone `{title}.sup`, then OCR it into an SRT named `{transcode-name}.{lang}.srt` — the `{title}-{res}-hevc` base the dv/4k pipelines would give this input, plus the language suffix (the `subs` pipeline, TUI-only)
- OCR is **English only**: an empty reported language falls back to `eng`; any other track language fails the run up front (`Error: track language '<lang>' is not supported — English (eng) only`), before anything is extracted — only eng.traineddata ships in the image, so warn-skip or wrong-model OCR would silently produce junk
- An always-on post-fix turns every `|` in the SRT into `I` (tesseract regularly misreads standalone capital-I glyphs as pipes); replaces the old manual `pgstosrt.sh` sed step, no config knob

## Pipelines

Selection: both entry points ffprobe the input and preselect `dv` when it carries DV Profile 7, else `4k`. The TUI lets you switch (picking `dv` on a non-DV input shows a warning); headless auto-detects the same way unless `-pipeline dv|4k` is given. `subs` is TUI-only — it needs a PGS track selection that headless has no flag to express, so headless rejects it rather than guessing a track.

Division of labor: **ffmpeg+QSV does all video work; dovi_tool only touches DV metadata / bitstream placement** (it does not re-encode video).

### dv — Dolby Vision P7 → P8.1

1. **RPU out + convert** — `dovi_tool -m 2 extract-rpu input.mkv -o rpu_p81.bin`
   - dovi_tool reads MKV directly; mode 2 = convert the P7 RPU to Profile 8.1 (removes the P7 FEL luma/chroma mapping). Mode 2 chosen over mode 5 (preserves mapping).
2. **Decode + re-encode** — ffmpeg with QSV
   - QSV-decode the 12-bit HDR base where supported (software decode otherwise)
   - Re-encode to 10-bit HEVC with `hevc_qsv` (bit depth 12 → 10); emit raw HEVC bitstream
   - No explicit PQ → SDR tone-map filter is applied — intentionally omitted (see Resolved issues)
3. **RPU in** — `dovi_tool inject-rpu -i sdr_base.hevc --rpu-in rpu_p81.bin -o dv_base.hevc`
4. **Mux** — mkvmerge: `mkvmerge --output "$out" --title "$base" "$TMP_DV" --no-video --no-attachments "$INPUT"`. `ffmpeg` was used originally but dropped/failed to preserve the DV RPU when wrapping raw HEVC; `mkvmerge` carries it through. Subtitle tracks are dropped by default (`--no-subtitles`); kept with `subs = copy`.

### 4k — plain HEVC re-encode (no DV)

One ffmpeg pass: decode the input (QSV where supported, software otherwise), re-encode the video with the configured encoder/preset/quality, and copy every audio track (`-c:a copy`) plus subtitle tracks when `subs = copy`. No dovi_tool or mkvmerge involvement.

### subs — PGS extraction + OCR (TUI only)

1. **Extract** — copies one PGS track out of the rip into a standalone `{title}.sup`: `ffmpeg -map 0:s:<n> -c:s copy`. The TUI lists the input's PGS tracks (with language/title) to pick from; headless rejects the pipeline.
2. **Language gate** — English only: empty / `eng` / `en` proceed with eng; any other track language fails the run before extraction (only eng data ships).
3. **OCR** — PgsToSrt ([Tentacule/PgsToSrt](https://github.com/Tentacule/PgsToSrt), AGPL-3.0, pinned GitHub release zip) converts the `.sup` to an OCR'd SRT named `{transcode-name}.{lang}.srt` (the transcode-style output base `{title}-{res}-hevc` plus the resolved language): `dotnet PgsToSrt.dll --input …sup --output …srt --tesseractlanguage eng`. It runs on the .NET 8 runtime baked into the image (pinned tarball), with tesseract/leptonica natives from Debian apt and eng.traineddata from the official tesseract-ocr/tessdata repo (Apache-2.0, pinned commit) — see README's Third-party note for the AGPL attribution. Because PgsToSrt exits 0 even when OCR fails, the pipeline checks that a non-empty `.srt` exists rather than trusting the exit code.
4. **Pipe fix** — every `|` in the SRT is replaced with `I` unconditionally (always on, no knob), then `=== DONE`.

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
