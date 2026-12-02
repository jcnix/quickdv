#!/usr/bin/env bash
# Quick & dirty: stream-copy the first 60 seconds of a mkv (no transcoding).
# Usage: ./trim_60.sh <input.mkv>
set -euo pipefail

[[ $# -ge 1 && -f "$1" ]] || { echo "Usage: $0 <input.mkv>" >&2; exit 1; }

out="$(basename "${1%.*}")_60s.mkv"
ffmpeg -hide_banner -loglevel warning -stats \
  -i "$1" \
  -t 60 \
  -c copy \
  -avoid_negative_ts make_zero \
  -y "$out"

echo "Wrote: $out"
