#!/usr/bin/env bash
#
# gen_dist_manifests.sh — Generate Homebrew Cask and Windows Winget manifests for a Mote release.
#
# Parses SHA-256 digests from SHA256SUMS.txt and writes:
#   - <out-dir>/homebrew/Casks/mote.rb
#   - <out-dir>/winget/Lynrando.Mote.yaml
#   - <out-dir>/winget/Lynrando.Mote.locale.en-US.yaml
#   - <out-dir>/winget/Lynrando.Mote.installer.yaml
#
# Usage:
#   ./scripts/gen_dist_manifests.sh \
#     --version v0.1.0 \
#     --checksums release-assets/SHA256SUMS.txt \
#     --out-dir dist \
#     --repo Lynrando/Mote

set -euo pipefail

CALLER_PWD="$(pwd)"

VERSION=""
CHECKSUMS_PATH=""
OUT_DIR="dist"
REPO="Lynrando/Mote"

usage() {
  cat <<'EOF'
Usage: scripts/gen_dist_manifests.sh [options]

Generate Homebrew Cask (`mote.rb`) and Windows Winget multi-file manifests
from a Mote release `SHA256SUMS.txt` file.

Options:
  --version <vX.Y.Z>    Release version tag (required, e.g. v0.1.0)
  --checksums <path>    Path to SHA256SUMS.txt (required)
  --out-dir <dir>       Output directory (default: dist)
  --repo <owner/name>   GitHub repository slug (default: Lynrando/Mote)
  -h, --help            Show this help text
EOF
}

log() {
  printf '[gen_dist_manifests] %s\n' "$*"
}

die() {
  printf '[gen_dist_manifests] ERROR: %s\n' "$*" >&2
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
    --checksums)
      require_value "$1" "$#"
      CHECKSUMS_PATH="$2"
      shift 2
      ;;
    --checksums=*)
      CHECKSUMS_PATH="${1#*=}"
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

if [[ -z "${VERSION}" ]]; then
  die "--version <vX.Y.Z> is required"
fi
if [[ "${VERSION}" == */* ]]; then
  die "invalid --version '${VERSION}'"
fi

if [[ -z "${CHECKSUMS_PATH}" ]]; then
  die "--checksums <path-to-SHA256SUMS.txt> is required"
fi
if [[ "${CHECKSUMS_PATH}" != /* && ! "${CHECKSUMS_PATH}" =~ ^[A-Za-z]:[\\/] ]]; then
  CHECKSUMS_PATH="${CALLER_PWD}/${CHECKSUMS_PATH}"
fi
if [[ ! -f "${CHECKSUMS_PATH}" ]]; then
  die "checksums file not found at '${CHECKSUMS_PATH}'"
fi

if [[ "${REPO}" != */* || "${REPO}" == /* || "${REPO}" == */ ]]; then
  die "invalid --repo '${REPO}'; expected '<owner>/<name>'"
fi
REPO_OWNER="${REPO%%/*}"

if [[ "${OUT_DIR}" != /* && ! "${OUT_DIR}" =~ ^[A-Za-z]:[\\/] ]]; then
  OUT_DIR="${CALLER_PWD}/${OUT_DIR}"
fi
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"

CLEAN_VERSION="${VERSION#v}"
CLEAN_VERSION="${CLEAN_VERSION#V}"
if [[ -z "${CLEAN_VERSION}" ]]; then
  die "invalid --version '${VERSION}'"
fi

lookup_sha256() {
  local target_name="$1"
  awk -v want="${target_name}" '
    NF >= 2 {
      hash = $1
      file = $2
      sub(/^\*/, "", file)
      sub(/^.*\//, "", file)
      if (file == want) {
        print hash
        exit 0
      }
    }
  ' "${CHECKSUMS_PATH}"
}

validate_sha256() {
  local hash="$1"
  local artifact="$2"
  if [[ -z "${hash}" ]]; then
    die "missing SHA-256 entry for '${artifact}' in ${CHECKSUMS_PATH}"
  fi
  if [[ ! "${hash}" =~ ^[0-9a-fA-F]{64}$ ]]; then
    die "invalid SHA-256 digest '${hash}' for '${artifact}' in ${CHECKSUMS_PATH}"
  fi
}

# Resolve release tag format from --version and SHA256SUMS.txt (supporting both vX.Y.Z and X.Y.Z).
RELEASE_TAG="${VERSION}"
if [[ -z "$(lookup_sha256 "Mote-${RELEASE_TAG}-darwin-arm64.dmg")" ]]; then
  if [[ -n "$(lookup_sha256 "Mote-v${CLEAN_VERSION}-darwin-arm64.dmg")" ]]; then
    RELEASE_TAG="v${CLEAN_VERSION}"
  elif [[ -n "$(lookup_sha256 "Mote-${CLEAN_VERSION}-darwin-arm64.dmg")" ]]; then
    RELEASE_TAG="${CLEAN_VERSION}"
  fi
fi

TAG_PREFIX=""
if [[ "${RELEASE_TAG}" == "v${CLEAN_VERSION}" ]]; then
  TAG_PREFIX="v"
fi

DARWIN_ARM64_DMG="Mote-${RELEASE_TAG}-darwin-arm64.dmg"
DARWIN_AMD64_DMG="Mote-${RELEASE_TAG}-darwin-amd64.dmg"
WINDOWS_AMD64_ZIP="Mote-${RELEASE_TAG}-windows-amd64.zip"
WINDOWS_ARM64_ZIP="Mote-${RELEASE_TAG}-windows-arm64.zip"
WIN_NESTED_EXE="Mote.exe"
if [[ -z "$(lookup_sha256 "${WINDOWS_AMD64_ZIP}")" ]]; then
  WINDOWS_AMD64_ZIP="mote-${RELEASE_TAG}-windows-amd64.zip"
  WINDOWS_ARM64_ZIP="mote-${RELEASE_TAG}-windows-arm64.zip"
  WIN_NESTED_EXE="mote.exe"
fi

DARWIN_ARM64_RAW="$(lookup_sha256 "${DARWIN_ARM64_DMG}")"
DARWIN_AMD64_RAW="$(lookup_sha256 "${DARWIN_AMD64_DMG}")"
WINDOWS_AMD64_RAW="$(lookup_sha256 "${WINDOWS_AMD64_ZIP}")"
WINDOWS_ARM64_RAW="$(lookup_sha256 "${WINDOWS_ARM64_ZIP}")"

validate_sha256 "${DARWIN_ARM64_RAW}" "${DARWIN_ARM64_DMG}"
validate_sha256 "${DARWIN_AMD64_RAW}" "${DARWIN_AMD64_DMG}"
validate_sha256 "${WINDOWS_AMD64_RAW}" "${WINDOWS_AMD64_ZIP}"
validate_sha256 "${WINDOWS_ARM64_RAW}" "${WINDOWS_ARM64_ZIP}"

DARWIN_ARM64_SHA="$(printf '%s' "${DARWIN_ARM64_RAW}" | tr '[:upper:]' '[:lower:]')"
DARWIN_AMD64_SHA="$(printf '%s' "${DARWIN_AMD64_RAW}" | tr '[:upper:]' '[:lower:]')"
WINDOWS_AMD64_SHA="$(printf '%s' "${WINDOWS_AMD64_RAW}" | tr '[:lower:]' '[:upper:]')"
WINDOWS_ARM64_SHA="$(printf '%s' "${WINDOWS_ARM64_RAW}" | tr '[:lower:]' '[:upper:]')"

# 1. Generate Homebrew Cask (`<out-dir>/homebrew/Casks/mote.rb`).
CASK_DIR="${OUT_DIR}/homebrew/Casks"
CASK_PATH="${CASK_DIR}/mote.rb"
mkdir -p "${CASK_DIR}"

if [[ -n "${TAG_PREFIX}" || "${RELEASE_TAG}" == "${CLEAN_VERSION}" ]]; then
  CASK_URL="https://github.com/${REPO}/releases/download/${TAG_PREFIX}#{version}/Mote-${TAG_PREFIX}#{version}-darwin-#{arch}.dmg"
else
  CASK_URL="https://github.com/${REPO}/releases/download/${RELEASE_TAG}/Mote-${RELEASE_TAG}-darwin-#{arch}.dmg"
fi

cat > "${CASK_PATH}" <<EOF
cask "mote" do
  arch arm: "arm64", intel: "amd64"

  version "${CLEAN_VERSION}"

  on_arm do
    sha256 "${DARWIN_ARM64_SHA}"
  end
  on_intel do
    sha256 "${DARWIN_AMD64_SHA}"
  end

  url "${CASK_URL}"
  name "Mote"
  desc "Local-first Markdown notes, Inbox, Agent Skills, Memory, Collections, and infinite vector Canvas"
  homepage "https://github.com/${REPO}"

  depends_on macos: ">= :ventura"

  app "Mote.app"

  zap trash: [
    "~/.mote",
    "~/Library/Application Support/Mote",
    "~/Library/Preferences/io.github.lynrando.mote.plist",
    "~/Library/Saved Application State/io.github.lynrando.mote.savedState",
  ]
end
EOF

# 2. Generate Windows Winget multi-file manifests (`<out-dir>/winget/*.yaml`).
WINGET_DIR="${OUT_DIR}/winget"
WINGET_VERSION_PATH="${WINGET_DIR}/Lynrando.Mote.yaml"
WINGET_LOCALE_PATH="${WINGET_DIR}/Lynrando.Mote.locale.en-US.yaml"
WINGET_INSTALLER_PATH="${WINGET_DIR}/Lynrando.Mote.installer.yaml"
mkdir -p "${WINGET_DIR}"

cat > "${WINGET_VERSION_PATH}" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.version.1.6.0.schema.json

PackageIdentifier: Lynrando.Mote
PackageVersion: ${CLEAN_VERSION}
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.6.0
EOF

cat > "${WINGET_LOCALE_PATH}" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.defaultLocale.1.6.0.schema.json

PackageIdentifier: Lynrando.Mote
PackageVersion: ${CLEAN_VERSION}
PackageLocale: en-US
Publisher: Lynran
PublisherUrl: https://github.com/${REPO_OWNER}
PublisherSupportUrl: https://github.com/${REPO}/issues
Author: Lynran
PackageName: Mote
PackageUrl: https://github.com/${REPO}
License: AGPL-3.0-only
LicenseUrl: https://github.com/${REPO}/blob/main/LICENSE
ShortDescription: Local-first Markdown notes, Agent Skills, Memory, Collections, and infinite vector Canvas.
Moniker: mote
Tags:
  - canvas
  - cli
  - knowledge-base
  - markdown
  - mcp
  - notes
ReleaseNotesUrl: https://github.com/${REPO}/releases/tag/${RELEASE_TAG}
ManifestType: defaultLocale
ManifestVersion: 1.6.0
EOF

cat > "${WINGET_INSTALLER_PATH}" <<EOF
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.installer.1.6.0.schema.json

PackageIdentifier: Lynrando.Mote
PackageVersion: ${CLEAN_VERSION}
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
  - RelativeFilePath: ${WIN_NESTED_EXE}
    PortableCommandAlias: mote
Protocols:
  - mote
FileExtensions:
  - md
  - markdown
  - mdown
  - mkd
Installers:
  - Architecture: x64
    InstallerUrl: https://github.com/${REPO}/releases/download/${RELEASE_TAG}/${WINDOWS_AMD64_ZIP}
    InstallerSha256: ${WINDOWS_AMD64_SHA}
  - Architecture: arm64
    InstallerUrl: https://github.com/${REPO}/releases/download/${RELEASE_TAG}/${WINDOWS_ARM64_ZIP}
    InstallerSha256: ${WINDOWS_ARM64_SHA}
ManifestType: installer
ManifestVersion: 1.6.0
EOF

log "Generated distribution manifests in ${OUT_DIR}:"
log "  - ${CASK_PATH}"
log "  - ${WINGET_VERSION_PATH}"
log "  - ${WINGET_LOCALE_PATH}"
log "  - ${WINGET_INSTALLER_PATH}"
