#!/usr/bin/env bash
#
# package_linux.sh — Package Mote for Linux (.deb package, AppDir, and optional .AppImage).
#
# Builds a Debian 2.0 `.deb` package (`mote_<clean_ver>_<arch>.deb`) with desktop entry,
# `mote://` URL scheme + Markdown MIME associations, and hicolor 256x256 & 512x512 icons,
# plus an AppImage-ready `Mote-<ver>-linux-<arch>.AppDir` (and `.AppImage` if `appimagetool`
# is installed in PATH).
#
# Uses `dpkg-deb --build --root-owner-group` when available, and seamlessly falls back
# to assembling a standard Debian `2.0` `ar` archive (`debian-binary`, `control.tar.gz`,
# `data.tar.gz`) via `python3` on non-Debian hosts (such as macOS).
#
# Usage:
#   ./scripts/package_linux.sh [options]
#
# Options:
#   --version <ver>         Release version (default: exact git tag, or "0.0.1-dev")
#   --commit <sha>          Short git commit SHA when compiling from source
#   --arch <amd64|arm64>    Target Linux architecture (default: host GOARCH / uname -m)
#   --bin <path>            Path to prebuilt Linux `mote` binary (compiles ./cmd/mote if omitted)
#   --out-dir <dir>         Output directory for packaged artifacts (default: dist)
#   --artifacts-file <path> Write generated distributable artifact paths (one per line)
#   -h, --help              Show this help message and exit

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
CALLER_PWD="$(pwd)"

VERSION=""
COMMIT=""
ARCH=""
BIN_PATH=""
OUT_DIR="dist"
ARTIFACTS_FILE=""

ICON_256="${REPO_ROOT}/build/icons/mote-icon-256.png"
ICON_512="${REPO_ROOT}/build/icons/mote-icon-512.png"

usage() {
  cat <<'EOF'
Usage: scripts/package_linux.sh [options]

Package Mote for Linux (.deb package, AppDir bundle, and optional .AppImage).

Options:
  --version <ver>         Release version (default: exact git tag, or "0.0.1-dev")
  --commit <sha>          Git commit SHA when building binary from source
  --arch <amd64|arm64>    Target Linux architecture (default: amd64 or arm64 from host)
  --bin <path>            Path to prebuilt Linux `mote` binary (builds ./cmd/mote if omitted)
  --out-dir <dir>         Output directory (default: dist)
  --artifacts-file <path> Write generated distributable artifact paths (one per line)
  -h, --help              Show this help text
EOF
}

log() {
  printf '[package_linux] %s\n' "$*"
}

die() {
  printf '[package_linux] ERROR: %s\n' "$*" >&2
  exit 1
}

require_value() {
  local flag="$1"
  local remaining="$2"
  if [[ "${remaining}" -lt 2 ]]; then
    die "missing value for ${flag} (run with --help for usage)"
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      require_value "$1" "$#"
      VERSION="$2"
      shift 2
      ;;
    --version=*)
      VERSION="${1#*=}"
      shift
      ;;
    --commit)
      require_value "$1" "$#"
      COMMIT="$2"
      shift 2
      ;;
    --commit=*)
      COMMIT="${1#*=}"
      shift
      ;;
    --arch)
      require_value "$1" "$#"
      ARCH="$2"
      shift 2
      ;;
    --arch=*)
      ARCH="${1#*=}"
      shift
      ;;
    --bin)
      require_value "$1" "$#"
      BIN_PATH="$2"
      shift 2
      ;;
    --bin=*)
      BIN_PATH="${1#*=}"
      shift
      ;;
    --out-dir)
      require_value "$1" "$#"
      OUT_DIR="$2"
      shift 2
      ;;
    --out-dir=*)
      OUT_DIR="${1#*=}"
      shift
      ;;
    --artifacts-file)
      require_value "$1" "$#"
      ARTIFACTS_FILE="$2"
      shift 2
      ;;
    --artifacts-file=*)
      ARTIFACTS_FILE="${1#*=}"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die "unknown option: $1 (run with --help for usage)"
      ;;
  esac
done

if [[ -z "${VERSION}" ]]; then
  VERSION="$(git -C "${REPO_ROOT}" describe --tags --exact-match 2>/dev/null || echo "0.0.1-dev")"
fi

if [[ -z "${COMMIT}" ]]; then
  COMMIT="$(git -C "${REPO_ROOT}" rev-parse --short HEAD 2>/dev/null || echo "none")"
fi

if [[ -z "${ARCH}" ]]; then
  if command -v go >/dev/null 2>&1; then
    ARCH="$(go env GOARCH)"
  else
    case "$(uname -m)" in
      x86_64|amd64) ARCH="amd64" ;;
      aarch64|arm64) ARCH="arm64" ;;
      *) die "could not auto-detect architecture from '$(uname -m)'; pass --arch <amd64|arm64>" ;;
    esac
  fi
fi

case "${ARCH}" in
  amd64)
    APPIMAGE_ARCH="x86_64"
    ;;
  arm64)
    APPIMAGE_ARCH="aarch64"
    ;;
  *)
    die "unsupported --arch '${ARCH}'; expected 'amd64' or 'arm64'"
    ;;
esac

if [[ -z "${VERSION}" || "${VERSION}" == */* ]]; then
  die "invalid --version '${VERSION}'"
fi

# Normalize Debian policy version: strip leading v/V, replace underscores, ensure leading digit.
CLEAN_VER="${VERSION#v}"
CLEAN_VER="${CLEAN_VER#V}"
CLEAN_VER="${CLEAN_VER//_/-}"
if [[ -z "${CLEAN_VER}" ]]; then
  die "invalid --version '${VERSION}'"
fi
if [[ ! "${CLEAN_VER}" =~ ^[0-9] ]]; then
  CLEAN_VER="0.${CLEAN_VER}"
fi

if [[ ! -f "${ICON_256}" ]]; then
  die "missing 256x256 application icon at ${ICON_256}"
fi
if [[ ! -f "${ICON_512}" ]]; then
  die "missing 512x512 application icon at ${ICON_512}"
fi

if [[ "${OUT_DIR}" != /* && ! "${OUT_DIR}" =~ ^[A-Za-z]:[\\/] ]]; then
  OUT_DIR="${CALLER_PWD}/${OUT_DIR}"
fi
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"

if [[ -n "${ARTIFACTS_FILE}" ]]; then
  if [[ "${ARTIFACTS_FILE}" != /* && ! "${ARTIFACTS_FILE}" =~ ^[A-Za-z]:[\\/] ]]; then
    ARTIFACTS_FILE="${CALLER_PWD}/${ARTIFACTS_FILE}"
  fi
  mkdir -p "$(dirname "${ARTIFACTS_FILE}")"
fi

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/mote-package-linux.XXXXXX")"
cleanup() {
  rm -rf "${WORK_DIR}"
}
trap cleanup EXIT

STAGED_BIN="${WORK_DIR}/mote"
if [[ -n "${BIN_PATH}" ]]; then
  if [[ "${BIN_PATH}" != /* && ! "${BIN_PATH}" =~ ^[A-Za-z]:[\\/] ]]; then
    BIN_PATH="${CALLER_PWD}/${BIN_PATH}"
  fi
  if [[ ! -f "${BIN_PATH}" ]]; then
    die "binary not found at --bin '${BIN_PATH}'"
  fi
  log "Using prebuilt Linux binary ${BIN_PATH}"
  cp "${BIN_PATH}" "${STAGED_BIN}"
else
  command -v go >/dev/null 2>&1 || die "go toolchain not found in PATH (pass --bin <path> or install Go)"
  LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}"
  log "Building ./cmd/mote for linux/${ARCH} (version=${VERSION}, commit=${COMMIT})"
  (
    cd "${REPO_ROOT}"
    CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" go build \
      -trimpath \
      -ldflags "${LDFLAGS}" \
      -o "${STAGED_BIN}" \
      ./cmd/mote
  )
fi
chmod 0755 "${STAGED_BIN}"

# 1. Stage and build Debian .deb package (`mote_<clean_ver>_<arch>.deb`).
DEB_NAME="mote_${CLEAN_VER}_${ARCH}.deb"
DEB_PATH="${OUT_DIR}/${DEB_NAME}"
DEB_ROOT="${WORK_DIR}/deb_root"

mkdir -p \
  "${DEB_ROOT}/DEBIAN" \
  "${DEB_ROOT}/usr/bin" \
  "${DEB_ROOT}/usr/share/applications" \
  "${DEB_ROOT}/usr/share/icons/hicolor/256x256/apps" \
  "${DEB_ROOT}/usr/share/icons/hicolor/512x512/apps"

cp "${STAGED_BIN}" "${DEB_ROOT}/usr/bin/mote"
chmod 0755 "${DEB_ROOT}/usr/bin/mote"

cp "${ICON_256}" "${DEB_ROOT}/usr/share/icons/hicolor/256x256/apps/mote.png"
chmod 0644 "${DEB_ROOT}/usr/share/icons/hicolor/256x256/apps/mote.png"

cp "${ICON_512}" "${DEB_ROOT}/usr/share/icons/hicolor/512x512/apps/mote.png"
chmod 0644 "${DEB_ROOT}/usr/share/icons/hicolor/512x512/apps/mote.png"

cat > "${DEB_ROOT}/usr/share/applications/mote.desktop" <<'EOF'
[Desktop Entry]
Version=1.0
Type=Application
Name=Mote
GenericName=Markdown Notes & Canvas
Comment=Local-first pure-Go Markdown notes, Collections, and infinite vector Canvas
Exec=/usr/bin/mote %U
Icon=mote
Terminal=false
Categories=Office;Utility;TextEditor;
MimeType=text/markdown;text/x-markdown;x-scheme-handler/mote;
StartupWMClass=mote
Keywords=markdown;notes;canvas;collections;knowledge;
EOF
chmod 0644 "${DEB_ROOT}/usr/share/applications/mote.desktop"

INSTALLED_SIZE="$(du -sk "${DEB_ROOT}/usr" | awk '{print $1}')"
if [[ -z "${INSTALLED_SIZE}" || "${INSTALLED_SIZE}" -lt 1 ]]; then
  INSTALLED_SIZE=1
fi

cat > "${DEB_ROOT}/DEBIAN/control" <<EOF
Package: mote
Version: ${CLEAN_VER}
Section: editors
Priority: optional
Architecture: ${ARCH}
Maintainer: Lynran <lynrando@users.noreply.github.com>
Installed-Size: ${INSTALLED_SIZE}
Homepage: https://github.com/Lynrando/Mote
Description: Local-first Markdown notes, Collections, and infinite vector Canvas
 Mote is a 100% pure-Go desktop workspace combining Markdown block notes,
 live HTML blocks, multi-view Collections, an infinite vector Canvas,
 standalone CLI, and a built-in MCP server for AI agents.
EOF
chmod 0644 "${DEB_ROOT}/DEBIAN/control"
find "${DEB_ROOT}" -type d -exec chmod 0755 {} +

rm -f "${DEB_PATH}"
if [[ "${MOTE_FORCE_PYTHON_DEB:-0}" != "1" ]] && command -v dpkg-deb >/dev/null 2>&1; then
  log "Building ${DEB_PATH} with dpkg-deb"
  dpkg-deb --build --root-owner-group -Zgzip "${DEB_ROOT}" "${DEB_PATH}"
else
  command -v python3 >/dev/null 2>&1 || die "neither dpkg-deb nor python3 is available to build ${DEB_PATH}"
  log "Building ${DEB_PATH} via python3 Debian 2.0 ar fallback"
  python3 - "${DEB_ROOT}" "${DEB_PATH}" <<'PYEOF'
import gzip
import io
import os
import stat
import sys
import tarfile
import time

deb_root = os.path.abspath(sys.argv[1])
deb_path = os.path.abspath(sys.argv[2])
mtime = int(os.environ.get("SOURCE_DATE_EPOCH", int(time.time())))


def reset_root_tarinfo(ti, mode):
    ti.uid = 0
    ti.gid = 0
    ti.uname = "root"
    ti.gname = "root"
    ti.mtime = mtime
    ti.mode = mode
    return ti


def build_tar_gz(entries):
    raw_tar = io.BytesIO()
    with tarfile.open(fileobj=raw_tar, mode="w", format=tarfile.GNU_FORMAT) as tf:
        root_info = tarfile.TarInfo(name="./")
        root_info.type = tarfile.DIRTYPE
        reset_root_tarinfo(root_info, 0o755)
        tf.addfile(root_info)

        for arc_rel, fs_path in entries:
            st = os.lstat(fs_path)
            if stat.S_ISDIR(st.st_mode):
                name = "./" + arc_rel.rstrip("/") + "/"
                ti = tarfile.TarInfo(name=name)
                ti.type = tarfile.DIRTYPE
                reset_root_tarinfo(ti, 0o755)
                tf.addfile(ti)
            elif stat.S_ISLNK(st.st_mode):
                ti = tarfile.TarInfo(name="./" + arc_rel)
                ti.type = tarfile.SYMTYPE
                ti.linkname = os.readlink(fs_path)
                reset_root_tarinfo(ti, 0o777)
                tf.addfile(ti)
            elif stat.S_ISREG(st.st_mode):
                ti = tarfile.TarInfo(name="./" + arc_rel)
                ti.type = tarfile.REGTYPE
                ti.size = st.st_size
                mode = 0o755 if (st.st_mode & stat.S_IXUSR) else 0o644
                reset_root_tarinfo(ti, mode)
                with open(fs_path, "rb") as f:
                    tf.addfile(ti, f)

    gz_buf = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=gz_buf, compresslevel=9, mtime=0) as gz:
        gz.write(raw_tar.getvalue())
    return gz_buf.getvalue()


control_dir = os.path.join(deb_root, "DEBIAN")
control_entries = []
for name in sorted(os.listdir(control_dir)):
    control_entries.append((name, os.path.join(control_dir, name)))
control_tar_gz = build_tar_gz(control_entries)

data_entries = []
for cur_root, dirs, files in os.walk(deb_root):
    dirs[:] = sorted(d for d in dirs if not (cur_root == deb_root and d == "DEBIAN"))
    files = sorted(files)
    rel_dir = os.path.relpath(cur_root, deb_root).replace(os.sep, "/")
    if rel_dir != ".":
        data_entries.append((rel_dir, cur_root))
    for fname in files:
        full = os.path.join(cur_root, fname)
        rel_file = fname if rel_dir == "." else f"{rel_dir}/{fname}"
        data_entries.append((rel_file, full))
data_tar_gz = build_tar_gz(data_entries)


def ar_member(name, payload):
    header = (
        f"{name:<16}"
        f"{mtime:<12d}"
        f"{0:<6d}"
        f"{0:<6d}"
        f"{'100644':<8}"
        f"{len(payload):<10d}"
        "`\n"
    ).encode("ascii")
    assert len(header) == 60, f"invalid ar header length: {len(header)}"
    pad = b"\n" if (len(payload) % 2 == 1) else b""
    return header + payload + pad


with open(deb_path, "wb") as out:
    out.write(b"!<arch>\n")
    out.write(ar_member("debian-binary", b"2.0\n"))
    out.write(ar_member("control.tar.gz", control_tar_gz))
    out.write(ar_member("data.tar.gz", data_tar_gz))
PYEOF
fi

# 2. Stage Mote-<ver>-linux-<arch>.AppDir (and build .AppImage if appimagetool is available).
APPDIR_NAME="Mote-${VERSION}-linux-${ARCH}.AppDir"
APPDIR_PATH="${OUT_DIR}/${APPDIR_NAME}"
APPIMAGE_NAME="Mote-${VERSION}-linux-${ARCH}.AppImage"
APPIMAGE_PATH="${OUT_DIR}/${APPIMAGE_NAME}"

log "Staging ${APPDIR_PATH}"
rm -rf "${APPDIR_PATH}"
mkdir -p \
  "${APPDIR_PATH}/usr/bin" \
  "${APPDIR_PATH}/usr/share/applications" \
  "${APPDIR_PATH}/usr/share/icons/hicolor/256x256/apps" \
  "${APPDIR_PATH}/usr/share/icons/hicolor/512x512/apps"

cp "${STAGED_BIN}" "${APPDIR_PATH}/usr/bin/mote"
chmod 0755 "${APPDIR_PATH}/usr/bin/mote"

cp "${ICON_256}" "${APPDIR_PATH}/mote.png"
chmod 0644 "${APPDIR_PATH}/mote.png"
ln -sf mote.png "${APPDIR_PATH}/.DirIcon"

cp "${ICON_256}" "${APPDIR_PATH}/usr/share/icons/hicolor/256x256/apps/mote.png"
chmod 0644 "${APPDIR_PATH}/usr/share/icons/hicolor/256x256/apps/mote.png"
cp "${ICON_512}" "${APPDIR_PATH}/usr/share/icons/hicolor/512x512/apps/mote.png"
chmod 0644 "${APPDIR_PATH}/usr/share/icons/hicolor/512x512/apps/mote.png"

cat > "${APPDIR_PATH}/mote.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Mote
GenericName=Markdown Notes & Canvas
Comment=Local-first pure-Go Markdown notes, Collections, and infinite vector Canvas
Exec=mote %U
Icon=mote
Terminal=false
Categories=Office;Utility;TextEditor;
MimeType=text/markdown;text/x-markdown;x-scheme-handler/mote;
StartupWMClass=mote
Keywords=markdown;notes;canvas;collections;knowledge;
X-AppImage-Version=${CLEAN_VER}
EOF
chmod 0644 "${APPDIR_PATH}/mote.desktop"
cp "${APPDIR_PATH}/mote.desktop" "${APPDIR_PATH}/usr/share/applications/mote.desktop"

cat > "${APPDIR_PATH}/AppRun" <<'EOF'
#!/usr/bin/env sh
set -eu
SELF="$(readlink -f "$0")"
HERE="${SELF%/*}"
export PATH="${HERE}/usr/bin:${PATH:-}"
exec "${HERE}/usr/bin/mote" "$@"
EOF
chmod 0755 "${APPDIR_PATH}/AppRun"

GENERATED_ARTIFACTS=("${DEB_PATH}")

if command -v appimagetool >/dev/null 2>&1; then
  log "Building ${APPIMAGE_PATH} with appimagetool (ARCH=${APPIMAGE_ARCH}, APPIMAGE_EXTRACT_AND_RUN=1)"
  rm -f "${APPIMAGE_PATH}"
  APPIMAGE_EXTRACT_AND_RUN=1 ARCH="${APPIMAGE_ARCH}" appimagetool --no-appstream "${APPDIR_PATH}" "${APPIMAGE_PATH}"
  chmod 0755 "${APPIMAGE_PATH}"
  GENERATED_ARTIFACTS+=("${APPIMAGE_PATH}")
else
  log "appimagetool not found in PATH; staged AppDir at ${APPDIR_PATH} (skipping .AppImage build)"
fi

if [[ -n "${ARTIFACTS_FILE}" ]]; then
  printf '%s\n' "${GENERATED_ARTIFACTS[@]}" > "${ARTIFACTS_FILE}"
fi

log "Done! Packaged Linux artifacts in ${OUT_DIR}:"
log "  - ${DEB_PATH}"
log "  - ${APPDIR_PATH}"
if [[ -f "${APPIMAGE_PATH}" ]]; then
  log "  - ${APPIMAGE_PATH}"
fi
