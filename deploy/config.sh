# config.sh — central deploy + encode configuration.
# Sourced by deploy.sh and test/run_test.sh (the TUI carries its own built-in
# defaults and does not read this file). Every value can be overridden from
# the environment, e.g.:
#   GLOBAL_QUALITY=25 ./test/run_test.sh

# Where this ships to: an SSH-reachable GPU host and the media dir on it.
# Both are required — set them per-run or in your environment, e.g.
#   HOST=my-gpu REMOTE_DIR=/srv/media ./deploy.sh
HOST="${HOST:-}"
REMOTE_DIR="${REMOTE_DIR:-}"
if [[ -z "$HOST" || -z "$REMOTE_DIR" ]]; then
  echo "Error: HOST and REMOTE_DIR must be set (e.g. HOST=my-gpu REMOTE_DIR=/srv/media)." >&2
  exit 1
fi
# Input file to transcode. Relative paths resolve against REMOTE_DIR; absolute
# paths may live anywhere on the host (their parent dir is mounted at /input).
INPUT_FILE="${INPUT_FILE:-test.mkv}"
OUT_DIR="${OUT_DIR:-$REMOTE_DIR/transcoded}"

# QSV render node passed into the container (same path inside the container).
# Example value — adjust to your machine's /dev/dri/renderD12N.
DEVICE="${DEVICE:-/dev/dri/renderD128}"
ENCODER="${ENCODER:-hevc_qsv}"
PRESET="${PRESET:-veryslow}"
GLOBAL_QUALITY="${GLOBAL_QUALITY:-20}"

# Docker image: the whole app (TUI binary + ffmpeg QSV, dovi_tool, mkvtoolnix).
IMAGE="${IMAGE:-quickdv:local}"

# --- Shared mount/path helpers (used by test/run_test.sh) ---
# The container sees REMOTE_DIR at /data. When the input file lives outside
# REMOTE_DIR, its parent directory is additionally mounted at /input (via the
# EXTRA_MOUNT set below).

# resolve_input <input-file>
# Resolve an input file (absolute, or relative to REMOTE_DIR) to:
#   REMOTE_INPUT     the path on the host
#   CONTAINER_INPUT  the path visible inside the container
#   INPUT_PARENT     the input's parent dir on the host
#   EXTRA_MOUNT      the extra `-v` flag for docker run ("" if not needed)
resolve_input() {
  local input_file="$1"
  case "$input_file" in
    /*) REMOTE_INPUT="$input_file" ;;
    *)  REMOTE_INPUT="$REMOTE_DIR/$input_file" ;;
  esac
  INPUT_PARENT="$(dirname "$REMOTE_INPUT")"

  if [[ "$REMOTE_INPUT" == "$REMOTE_DIR"/* ]]; then
    CONTAINER_INPUT="/data${REMOTE_INPUT#"$REMOTE_DIR"}"
    EXTRA_MOUNT=""
  else
    [[ "$INPUT_PARENT" != "/" ]] || {
      echo "Error: input file lives in / — move it to a subdirectory." >&2
      return 1
    }
    EXTRA_MOUNT="-v '$INPUT_PARENT:/input'"
    CONTAINER_INPUT="/input/$(basename "$REMOTE_INPUT")"
  fi
}

# host_to_container <host-path>
# Translate a host path to its in-container equivalent (call resolve_input
# first; this may reference the EXTRA_MOUNT /input mount). Sets
# CONTAINER_PATH. Returns 1 if the path is not visible inside the container.
host_to_container() {
  local p="$1"
  if [[ "$p" == "$REMOTE_DIR"/* ]]; then
    CONTAINER_PATH="/data${p#"$REMOTE_DIR"}"
  elif [[ -n "$EXTRA_MOUNT" && "$p" == "$INPUT_PARENT" ]]; then
    CONTAINER_PATH="/input"
  elif [[ -n "$EXTRA_MOUNT" && "$p" == "$INPUT_PARENT"/* ]]; then
    CONTAINER_PATH="/input${p#"$INPUT_PARENT"}"
  else
    return 1
  fi
}
