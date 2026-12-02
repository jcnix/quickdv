#!/usr/bin/env bash
# DV P7 -> P8.1 End-to-End Test Runner
# Pre-checks the input, deploys (via deploy.sh), runs the transcode headlessly
# inside the quickdv container, and verifies the output.
#
# The input (INPUT_FILE) may live anywhere on the host: relative paths resolve
# against REMOTE_DIR, and files outside REMOTE_DIR get their parent directory
# additionally mounted into the container at /input.
#
# Set SKIP_DEPLOY=1 to skip the deploy step (e.g. you just ran ./deploy.sh).
set -euo pipefail

# Shared config lives in deploy/ at the repo root (one level up from this script).
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
source "$ROOT/deploy/config.sh"

# Remote input path + container view (see resolve_input in config.sh).
# Relative INPUT_FILE resolves against REMOTE_DIR; absolute paths may point
# anywhere on the host (parent dir mounted at /input).
resolve_input "$INPUT_FILE" || exit 1

# Translate the host output dir to a container path and pass it to the script
# explicitly, so OUT_DIR overrides take effect inside the container too.
if ! host_to_container "$OUT_DIR"; then
  echo "Error: OUT_DIR '$OUT_DIR' is not mounted into the container." >&2
  echo "       It must live under $REMOTE_DIR or under the input's parent dir." >&2
  exit 1
fi
OUT_CONTAINER="$CONTAINER_PATH"

# Helper to run an arbitrary remote command. PATH includes the remote user's
# ~/bin so bare-metal ffprobe is found for the pre-check / verify steps.
remote_cmd() {
  ssh "$HOST" "export PATH=\$HOME/bin:\$PATH; $1"
}

# Assertion reporting.
FAIL_COUNT=0
assert_pass() {
  if [ "$1" -eq 0 ]; then
    echo "[  OK  ] $2"
  else
    echo "[ FAIL ] $2"
    FAIL_COUNT=$((FAIL_COUNT + 1))
  fi
}

echo ">> Starting DV P7 -> P8.1 End-to-End Test"

# 1. PRE-CHECK: input file is DV P7
echo ">> Verifying input: $REMOTE_INPUT is DV P7..."
INPUT_INFO=$(remote_cmd "ffprobe -v error -show_streams '$REMOTE_INPUT'")
if echo "$INPUT_INFO" | grep -q "dv_profile=7" && echo "$INPUT_INFO" | grep -q "el_present_flag=1"; then
  assert_pass 0 "Input is DV P7 (profile: 7, el flag: 1)"
else
  echo "Error: Input file $REMOTE_INPUT does not appear to be DV P7."
  echo "Found side data info:"
  echo "$INPUT_INFO" | grep -A 15 "\[SIDE_DATA\]"
  exit 1
fi

# 2. DEPLOY (build image + ship to host) — skip with SKIP_DEPLOY=1
if [[ "${SKIP_DEPLOY:-0}" == "1" ]]; then
  echo ">> SKIP_DEPLOY=1 — not deploying."
else
  echo ">> Deploying (build image + ship to host)..."
  bash "$ROOT/deploy.sh"
fi

# 3. CLEANUP (stale output; temp files are now in the container's /tmp)
echo ">> Cleaning up stale files on $HOST..."
remote_cmd "rm -f '$OUT_DIR'/*.mkv '$OUT_DIR'/*.tmp"

# 4. RUN TRANSCODE (headless, inside the quickdv container)
echo ">> Running transcode on $HOST (image: $IMAGE)..."
DOCKER_RUN="docker run --rm --device '$DEVICE' -v '$REMOTE_DIR:/data' $EXTRA_MOUNT -e DEVICE='$DEVICE' -e ENCODER='$ENCODER' -e PRESET='$PRESET' -e GLOBAL_QUALITY='$GLOBAL_QUALITY' '$IMAGE' -run -pipeline dv '$CONTAINER_INPUT' '$OUT_CONTAINER'"
set +e
remote_cmd "$DOCKER_RUN"
TRANSCODE_STATUS=$?
set -e

if [ "$TRANSCODE_STATUS" -ne 0 ]; then
  echo ">> TRANSCODE FAILED (Exit code: $TRANSCODE_STATUS)"
fi

# 5. VERIFY FINAL OUTPUT: glob the freshly produced .mkv in $OUT_DIR
echo ">> Locating final output in $OUT_DIR..."
OUT_FILE="$(remote_cmd "find '$OUT_DIR' -maxdepth 1 -name '*.mkv' -print | head -n1" || true)"

if [[ -z "$OUT_FILE" ]]; then
  echo "[ FAIL ] No .mkv output found in $OUT_DIR"
  FAIL_COUNT=$((FAIL_COUNT + 1))
else
  echo ">> Verifying final output: $OUT_FILE"

  # A. Video stream sanity: hevc, 3840x2160, 10-bit (p010le; ffmpeg 9+ prints
  #    the renamed canonical alias "yuv420p10le" for the same format)
  VIDEO_INFO=$(remote_cmd "ffprobe -v error -show_streams '$OUT_FILE'") || true
  echo "$VIDEO_INFO" | grep -q "codec_name=hevc" &&
    echo "$VIDEO_INFO" | grep -q "width=3840" &&
    echo "$VIDEO_INFO" | grep -q "height=2160" &&
    echo "$VIDEO_INFO" | grep -Eq "pix_fmt=(p010le|yuv420p10le)"
  assert_pass $? "Video stream is 4K HEVC 10-bit (p010le)"

  # B. DOVI profile 8.1: profile: 8, el flag: 0, rpu flag: 1, bl flag: 1, compatibility id: 1
  OUTPUT_INFO=$(remote_cmd "ffprobe -v error -show_streams '$OUT_FILE'") || true
  echo "$OUTPUT_INFO" | grep -q "dv_profile=8" &&
    echo "$OUTPUT_INFO" | grep -q "el_present_flag=0" &&
    echo "$OUTPUT_INFO" | grep -q "rpu_present_flag=1" &&
    echo "$OUTPUT_INFO" | grep -q "bl_present_flag=1" &&
    echo "$OUTPUT_INFO" | grep -q "dv_bl_signal_compatibility_id=1"
  assert_pass $? "DOVI config is Profile 8.1 (profile: 8, el flag: 0, comp id: 1)"
fi

echo
if [ "$TRANSCODE_STATUS" -ne 0 ] || [ "$FAIL_COUNT" -gt 0 ]; then
  echo ">> TEST FAILED"
  exit 1
else
  echo ">> TEST PASSED"
  exit 0
fi
