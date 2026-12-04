# quickdv — the whole transcode app: the quickdv binary + pinned QSV deps.
#
# Two stages:
#   1. build the TUI from tui/ (static Go binary)
#   2. the runtime image (debian:trixie + the QSV toolchain) with the binary
#      installed, so running the container opens the TUI.
#
# Base is debian:trixie (Debian 13), a typical QSV host OS. The QSV path
# relies on the oneVPL backend stack a bare-metal host uses (verified by
# tracing a live encode with LD_DEBUG=libs), so the image installs exactly:
#
#   - BtbN ffmpeg (nearly-static, libvpl embedded) — the SAME pinned build as
#     the host, so the QSV encoder path is known-good
#   - dovi_tool (musl-static, pinned release)
#   - mkvtoolnix (distro package)
#   - the shared libs a real hevc_qsv encode dlopens at runtime:
#       libmfx-gen (oneVPL mfx-gen backend), libigdgmm, libvulkan, libdrm,
#       libva, and intel-media-va-driver (iHD VA-API driver, non-free)
#
# Pinned versions live in deps.env at the repo root. A weekly GitHub Actions
# workflow (bump-deps.yml) opens a PR when a new BtbN autobuild is published.
#
# The TUI owns the pipeline (ffmpeg / dovi_tool / mkvmerge) — there are no
# shell scripts to mount. The media dir is mounted at /data at run time.
#
# Run interactively (opens the TUI; adjust --device to your machine's QSV
# render node):
#   docker run --rm -it --device /dev/dri/renderD128 \
#     -v /path/to/media:/data quickdv:local
#
# Run headless (transcode one file, no TUI):
#   docker run --rm --device /dev/dri/renderD128 \
#     -v /path/to/media:/data quickdv:local -run file.mkv /path/to/media/out

# --- 1. build the TUI --------------------------------------------------------
FROM golang:1.27 AS build
WORKDIR /src
# go.mod/go.sum first so the module download is cached across source edits.
COPY tui/go.mod tui/go.sum ./
RUN go mod download
COPY tui/ .
RUN CGO_ENABLED=0 go build -o /out/quickdv ./cmd/quickdv

# --- 2. runtime ---------------------------------------------------------------
FROM debian:trixie

# Pinned deps live in deps.env (at repo root). Bump a version there to update.
COPY deps.env /deps.env

RUN set -eux; \
  . /deps.env; \
  # iHD (intel-media-va-driver) lives in non-free on trixie
  sed -i 's/^Components: main$/Components: main non-free-firmware non-free/' /etc/apt/sources.list.d/debian.sources; \
  apt-get update; \
  apt-get install -y --no-install-recommends \
  ca-certificates \
  curl \
  xz-utils \
  mkvtoolnix \
  libstdc++6 \
  libdrm2 \
  libigdgmm12 \
  libmfx-gen1.2 \
  libvulkan1 \
  libva2 \
  libva-drm2 \
  intel-media-va-driver-non-free; \
  \
  # ffmpeg (pinned BtbN build, verified against the release's checksums.sha256)
  ffmpeg_url="https://github.com/BtbN/FFmpeg-Builds/releases/download/${FFMPEG_RELEASE}/${FFMPEG_NAME}.tar.xz"; \
  curl -fL --retry 3 -o "/tmp/${FFMPEG_NAME}.tar.xz" "$ffmpeg_url"; \
  curl -fsL --retry 3 -o /tmp/checksums.sha256 \
    "https://github.com/BtbN/FFmpeg-Builds/releases/download/${FFMPEG_RELEASE}/checksums.sha256"; \
  grep "  ${FFMPEG_NAME}.tar.xz$" /tmp/checksums.sha256 > /tmp/ffmpeg.sha256; \
  cd /tmp && sha256sum -c ffmpeg.sha256; \
  cd -; \
  tar -xJf "/tmp/${FFMPEG_NAME}.tar.xz" -C /tmp; \
  install -m 0755 "/tmp/${FFMPEG_NAME}/bin/ffmpeg"  /usr/local/bin/ffmpeg; \
  install -m 0755 "/tmp/${FFMPEG_NAME}/bin/ffprobe" /usr/local/bin/ffprobe; \
  \
  # dovi_tool (pinned musl-static release, sha256-verified)
  dovi_url="https://github.com/quietvoid/dovi_tool/releases/download/${DOVI_TOOL_VERSION}/dovi_tool-${DOVI_TOOL_VERSION}-x86_64-unknown-linux-musl.tar.gz"; \
  curl -fL --retry 3 -o /tmp/dovi_tool.tar.gz "$dovi_url"; \
  echo "${DOVI_TOOL_SHA256}  /tmp/dovi_tool.tar.gz" | sha256sum -c -; \
  tar -xzf /tmp/dovi_tool.tar.gz -C /tmp; \
  install -m 0755 /tmp/dovi_tool /usr/local/bin/dovi_tool; \
  \
  rm -f "/tmp/${FFMPEG_NAME}.tar.xz" /tmp/ffmpeg.sha256 /tmp/checksums.sha256 \
        /tmp/dovi_tool.tar.gz /tmp/dovi_tool; \
  rm -rf "/tmp/${FFMPEG_NAME}" /var/lib/apt/lists/*; \
  \
  # build-time smoke checks: everything the pipeline needs must be present
  ffmpeg -hide_banner -encoders 2>/dev/null | grep -q hevc_qsv; \
  ffprobe -version | head -n1; \
  dovi_tool --version; \
  mkvmerge --version | head -n1

# The TUI binary (built in stage 1).
COPY --from=build /out/quickdv /usr/local/bin/quickdv

# The media dir is mounted at /data at run time.
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/quickdv"]
