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
#   - PgsToSrt (pinned release zip) + .NET 8 runtime + libtesseract5/
#     libleptonica6 + eng tessdata — PGS bitmap subs → SRT OCR
#   - mkvtoolnix (distro package)
#   - the shared libs a real hevc_qsv encode dlopens at runtime:
#       libmfx-gen (oneVPL mfx-gen backend), libigdgmm, libvulkan, libdrm,
#       libva, and intel-media-va-driver (iHD VA-API driver, non-free)
#
# Pinned versions live in deps.env at the repo root. A weekly GitHub Actions
# workflow (bump-deps.yml) opens a PR when a new BtbN autobuild is published.
#
# The TUI owns the pipeline (ffmpeg / dovi_tool / mkvmerge / PgsToSrt) — there are no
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
  unzip \
  mkvtoolnix \
  # PgsToSrt OCR stack: libtesseract.so.5 + libleptonica.so.6 natives, plus the
  # ICU library the .NET runtime requires (trixie has no dotnet apt packages).
  libtesseract5 \
  libleptonica6 \
  libicu76 \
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
  # PgsToSrt (pinned GitHub release zip, sha256-verified). Framework-dependent
  # .NET 8 build; the bundled x64/x86/runtimes payload is Windows-only and gets
  # dropped — native tesseract/leptonica come from apt instead.
  pgstosrt_url="https://github.com/Tentacule/PgsToSrt/releases/download/v${PGSTOSRT_VERSION}/PgsToStr-${PGSTOSRT_VERSION}.zip"; \
  curl -fL --retry 3 -o /tmp/pgstosrt.zip "$pgstosrt_url"; \
  echo "${PGSTOSRT_SHA256}  /tmp/pgstosrt.zip" | sha256sum -c -; \
  unzip -q /tmp/pgstosrt.zip -d /opt/pgstosrt; \
  rm -rf /opt/pgstosrt/x64 /opt/pgstosrt/x86 /opt/pgstosrt/runtimes; \
  \
  # .NET runtime (pinned official linux-x64 tarball, sha512-verified).
  dotnet_url="https://builds.dotnet.microsoft.com/dotnet/Runtime/${DOTNET_VERSION}/dotnet-runtime-${DOTNET_VERSION}-linux-x64.tar.gz"; \
  curl -fL --retry 3 -o /tmp/dotnet.tar.gz "$dotnet_url"; \
  echo "${DOTNET_SHA512}  /tmp/dotnet.tar.gz" | sha512sum -c -; \
  mkdir -p /usr/share/dotnet; \
  tar -xzf /tmp/dotnet.tar.gz -C /usr/share/dotnet; \
  ln -s /usr/share/dotnet/dotnet /usr/local/bin/dotnet; \
  \
  # tesseract eng language data (pinned tessdata commit, sha256-verified) into
  # PgsToSrt's default data dir — no --tesseractdata flag needed at runtime.
  tessdata_url="https://raw.githubusercontent.com/tesseract-ocr/tessdata/${TESSDATA_COMMIT}/eng.traineddata"; \
  curl -fL --retry 3 -o /tmp/eng.traineddata "$tessdata_url"; \
  echo "${TESSDATA_ENG_SHA256}  /tmp/eng.traineddata" | sha256sum -c -; \
  install -D -m 0644 /tmp/eng.traineddata /opt/pgstosrt/tessdata/eng.traineddata; \
  \
  rm -f "/tmp/${FFMPEG_NAME}.tar.xz" /tmp/ffmpeg.sha256 /tmp/checksums.sha256 \
        /tmp/dovi_tool.tar.gz /tmp/dovi_tool /tmp/pgstosrt.zip /tmp/dotnet.tar.gz \
        /tmp/eng.traineddata; \
  rm -rf "/tmp/${FFMPEG_NAME}" /var/lib/apt/lists/*; \
  \
  # build-time smoke checks: everything the pipeline needs must be present
  ffmpeg -hide_banner -encoders 2>/dev/null | grep -q hevc_qsv; \
  ffprobe -version | head -n1; \
  dovi_tool --version; \
  mkvmerge --version | head -n1; \
  # PgsToSrt must load the .NET runtime + its managed dlls. No pipe, so its exit
  # code counts (real OCR validation happens on the media host with a real .sup).
  dotnet /opt/pgstosrt/PgsToSrt.dll --help > /tmp/pgstosrt-help.txt 2>&1; \
  head -n1 /tmp/pgstosrt-help.txt

# The TUI binary (built in stage 1).
COPY --from=build /out/quickdv /usr/local/bin/quickdv

# The media dir is mounted at /data at run time.
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/quickdv"]
