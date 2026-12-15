#!/usr/bin/env bash
#
# install_macos.sh — One-line installer for Mote.app on macOS.
#
# Downloads the official Mote-<version>-darwin-<arch>.dmg from GitHub Releases,
# verifies its SHA-256 checksum against SHA256SUMS.txt, mounts the disk image,
# and installs Mote.app into /Applications (falling back to ~/Applications if
# /Applications is not writable). Because the binary is fetched via curl rather
# than a web browser, macOS does not attach a Gatekeeper quarantine flag.
#
# Quick install:
#   curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_macos.sh | bash
#
# Options:
#   --version <ver|latest>   GitHub Release tag to install (default: latest)
#   --dir <path>             Target Applications directory (default: /Applications or $MOTE_APP_DIR)
#   --arch <arm64|amd64>     Override macOS architecture auto-detection
#   --open                   Launch Mote.app immediately after installation
#   --repo <owner/repo>      GitHub repository (default: Lynrando/Mote)
#   -h, --help               Show this help message and exit

set -euo pipefail

REPO="${MOTE_REPO:-Lynrando/Mote}"
VERSION="latest"
APP_DIR="${MOTE_APP_DIR:-/Applications}"
APP_DIR_EXPLICIT=false
if [[ -n "${MOTE_APP_DIR:-}" ]]; then
  APP_DIR_EXPLICIT=true
fi
ARCH=""
OPEN_AFTER_INSTALL=false

usage() {
  cat <<'EOF'
Usage: install_macos.sh [options]

Install the Mote desktop app (Mote.app) on macOS from GitHub Releases with
SHA-256 verification and no Gatekeeper quarantine warning.

Options:
  --version <ver|latest>   GitHub Release tag (default: latest)
  --dir <path>             Target directory for Mote.app (default: /Applications)
  --arch <arm64|amd64>     Override detected architecture (arm64 or amd64)
  --open                   Open Mote.app automatically after installing
  --repo <owner/repo>      GitHub repository (default: Lynrando/Mote)
  -h, --help               Show this help text
EOF
}

log() {
  printf '[mote-macos] %s\n' "$*"
}

die() {
  printf '[mote-macos] ERROR: %s\n' "$*" >&2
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
    --dir)
      require_value "$1" "$#"
      APP_DIR="$2"
      APP_DIR_EXPLICIT=true
      shift 2
      ;;
    --dir=*)
      APP_DIR="${1#*=}"
      APP_DIR_EXPLICIT=true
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
    --open)
      OPEN_AFTER_INSTALL=true
      shift
      ;;
    --repo)
      require_value "$1" "$#"
      REPO="$2"
      shift 2
      ;;
    --repo=*)
      REPO="${1#*=}"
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

if [[ "$(uname -s)" != "Darwin" ]]; then
  die "this installer is for macOS only (detected: $(uname -s)). For Linux/CLI, use scripts/install_cli.sh."
fi

for cmd in curl hdiutil ditto shasum; do
  command -v "${cmd}" >/dev/null 2>&1 || die "required macOS tool not found: ${cmd}"
done

detect_arch() {
  # Prefer native arm64 on Apple Silicon even if Terminal is running under Rosetta 2.
  if [[ "$(sysctl -n hw.optional.arm64 2>/dev/null || echo 0)" == "1" ]]; then
    printf 'arm64'
    return
  fi
  case "$(uname -m)" in
    arm64|aarch64) printf 'arm64' ;;
    x86_64|amd64)  printf 'amd64' ;;
    *)             die "unsupported macOS architecture: $(uname -m)" ;;
  esac
}

if [[ -z "${ARCH}" ]]; then
  ARCH="$(detect_arch)"
fi

case "${ARCH}" in
  arm64|amd64) ;;
  *) die "unsupported --arch '${ARCH}'; expected 'arm64' or 'amd64'" ;;
esac

resolve_latest_tag() {
  local api_url="https://api.github.com/repos/${REPO}/releases/latest"
  local api_json=""
  api_json="$(curl -fsSL -H 'Accept: application/vnd.github+json' "${api_url}")"
  local tag=""
  tag="$(printf '%s\n' "${api_json}" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    | sed -n '1p')"
  if [[ -z "${tag}" ]]; then
    die "could not resolve latest release tag for ${REPO} (pass --version vX.Y.Z)"
  fi
  printf '%s' "${tag}"
}

TAG="${VERSION}"
if [[ "${TAG}" == "latest" ]]; then
  log "Resolving latest release from github.com/${REPO}..."
  TAG="$(resolve_latest_tag)"
fi

if [[ "${TAG}" == */* || -z "${TAG}" ]]; then
  die "invalid release version: '${TAG}'"
fi

# Choose writable destination directory; fall back to ~/Applications when /Applications is read-only.
if [[ "${APP_DIR_EXPLICIT}" == "false" && ! -w "${APP_DIR}" ]]; then
  APP_DIR="${HOME}/Applications"
  log "/Applications is not writable by $(id -un); installing to ${APP_DIR} instead"
fi

mkdir -p "${APP_DIR}"
APP_DIR="$(cd "${APP_DIR}" && pwd)"
if [[ ! -w "${APP_DIR}" ]]; then
  die "target directory is not writable: ${APP_DIR} (pass --dir ~/Applications to install per-user)"
fi

DEST_APP="${APP_DIR}/Mote.app"
if [[ -e "${DEST_APP}" && ! -w "${DEST_APP}" ]]; then
  die "existing ${DEST_APP} is not writable by $(id -un)"
fi

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/mote-macos-install.XXXXXX")"
MOUNT_DIR="${WORK_DIR}/mount"
MOUNTED=false
STAGE_APP=""
BACKUP_APP=""

cleanup() {
  if [[ "${MOUNTED}" == "true" ]]; then
    hdiutil detach "${MOUNT_DIR}" -quiet >/dev/null 2>&1 \
      || hdiutil detach "${MOUNT_DIR}" -force >/dev/null 2>&1 \
      || true
  fi
  if [[ -n "${STAGE_APP}" && -e "${STAGE_APP}" ]]; then
    rm -rf "${STAGE_APP}" >/dev/null 2>&1 || true
  fi
  rm -rf "${WORK_DIR}" >/dev/null 2>&1 || true
}
trap cleanup EXIT

DMG_NAME="Mote-${TAG}-darwin-${ARCH}.dmg"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
DMG_PATH="${WORK_DIR}/${DMG_NAME}"
SUMS_PATH="${WORK_DIR}/SHA256SUMS.txt"

log "Downloading ${DMG_NAME} (${TAG}, darwin/${ARCH})..."
curl -fL --progress-bar "${BASE_URL}/${DMG_NAME}" -o "${DMG_PATH}"

log "Verifying SHA-256 checksum..."
curl -fsSL "${BASE_URL}/SHA256SUMS.txt" -o "${SUMS_PATH}"
EXPECTED_SHA="$(awk -v name="${DMG_NAME}" '$2 == name || $2 == ("*" name) {print $1; exit}' "${SUMS_PATH}")"
if [[ -z "${EXPECTED_SHA}" ]]; then
  die "checksum entry for ${DMG_NAME} not found in SHA256SUMS.txt"
fi
ACTUAL_SHA="$(shasum -a 256 "${DMG_PATH}" | awk '{print $1}')"
if [[ "${ACTUAL_SHA}" != "${EXPECTED_SHA}" ]]; then
  die "SHA-256 mismatch for ${DMG_NAME} (expected ${EXPECTED_SHA}, got ${ACTUAL_SHA})"
fi

log "Mounting ${DMG_NAME}..."
mkdir -p "${MOUNT_DIR}"
hdiutil attach "${DMG_PATH}" -readonly -nobrowse -mountpoint "${MOUNT_DIR}" >/dev/null
MOUNTED=true

SRC_APP="${MOUNT_DIR}/Mote.app"
if [[ ! -d "${SRC_APP}" ]]; then
  die "mounted image ${DMG_NAME} did not contain Mote.app"
fi

# Stage into the destination directory first so replacement is an atomic same-volume rename.
STAGE_APP="${APP_DIR}/.Mote.app.install.$$"
BACKUP_APP="${APP_DIR}/.Mote.app.backup.$$"
rm -rf "${STAGE_APP}" "${BACKUP_APP}"

log "Installing Mote.app to ${DEST_APP}..."
ditto "${SRC_APP}" "${STAGE_APP}"

# Ensure no quarantine extended attribute is present on the installed bundle.
xattr -dr com.apple.quarantine "${STAGE_APP}" >/dev/null 2>&1 || true

if [[ -e "${DEST_APP}" ]]; then
  mv "${DEST_APP}" "${BACKUP_APP}"
  if ! mv "${STAGE_APP}" "${DEST_APP}"; then
    mv "${BACKUP_APP}" "${DEST_APP}" || true
    die "failed to replace ${DEST_APP}; restored previous installation"
  fi
  STAGE_APP=""
  rm -rf "${BACKUP_APP}"
else
  mv "${STAGE_APP}" "${DEST_APP}"
  STAGE_APP=""
fi

hdiutil detach "${MOUNT_DIR}" -quiet >/dev/null 2>&1 || hdiutil detach "${MOUNT_DIR}" -force >/dev/null 2>&1 || true
MOUNTED=false

log "Installed: ${DEST_APP}"
if [[ -x "${DEST_APP}/Contents/Resources/bin/mote-sidecar" ]]; then
  log "Version: $("${DEST_APP}/Contents/Resources/bin/mote-sidecar" --version)"
elif [[ -x "${DEST_APP}/Contents/MacOS/mote" ]]; then
  log "Version: $("${DEST_APP}/Contents/MacOS/mote" --version)"
fi

if [[ "${OPEN_AFTER_INSTALL}" == "true" ]]; then
  log "Launching Mote..."
  open "${DEST_APP}"
else
  log "Ready! Open Mote from Applications or run: open \"${DEST_APP}\""
fi
