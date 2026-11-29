#!/usr/bin/env bash
#
# install_cli.sh — Standalone installer for the zero-GUI Mote CLI and bundled Agent Skill.
#
# Installs the lightweight headless `mote` CLI binary (notes, blocks, collections,
# whiteboards, comments, import/export, local HTTP server, MCP stdio server, and
# embedded Agent Skill) without requiring the desktop GUI.
#
# Quick install (prebuilt GitHub Release binary + bundled Agent Skill):
#   curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_cli.sh | bash
#
# Build & install locally from source (requires Go):
#   ./scripts/install_cli.sh --from-source
#
# Options:
#   --version <ver|latest>          Release tag to install (default: latest)
#   --dir <path>                    Binary install directory (default: ~/.local/bin or $MOTE_INSTALL_DIR)
#   --prefix <path>                 Install binary into <path>/bin
#   --from-source                   Build pure-Go standalone CLI (-tags cli) locally instead of downloading
#   --skill-target <targets>        Agent Skill target: agents|claude|codex|cursor|agy|all (default: agents)
#   --skill-dir <path>              Install Agent Skill directly into custom directory (overrides --skill-target)
#   --no-skill                      Skip installing the bundled Mote Agent Skill
#   --repo <owner/repo>             GitHub repository (default: Lynrando/Mote)
#   -h, --help                      Show this help message and exit

set -euo pipefail

REPO="${MOTE_REPO:-Lynrando/Mote}"
VERSION="latest"
INSTALL_DIR="${MOTE_INSTALL_DIR:-${HOME}/.local/bin}"
FROM_SOURCE=false
INSTALL_SKILL=true
SKILL_TARGET="agents"
SKILL_DIR=""

usage() {
  cat <<'EOF'
Usage: install_cli.sh [options]

Install the standalone zero-GUI Mote CLI binary and its bundled Agent Skill.

Options:
  --version <ver|latest>          GitHub Release tag (default: latest)
  --dir <path>                    Install directory for `mote` (default: ~/.local/bin)
  --prefix <path>                 Install into <path>/bin
  --from-source                   Build locally with `go build -tags cli` (no GUI deps)
  --skill-target <targets>        Skill target: agents, claude, codex, cursor, agy, all
                                  (comma-separated allowed; default: agents -> ~/.agents/skills/mote)
  --skill-dir <path>              Custom Agent Skill directory (overrides --skill-target)
  --no-skill                      Skip installing the bundled Agent Skill
  --repo <owner/repo>             GitHub repository (default: Lynrando/Mote)
  -h, --help                      Show this help message
EOF
}

log() {
  printf '[mote-cli] %s\n' "$*"
}

die() {
  printf '[mote-cli] ERROR: %s\n' "$*" >&2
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
      INSTALL_DIR="$2"
      shift 2
      ;;
    --dir=*)
      INSTALL_DIR="${1#*=}"
      shift
      ;;
    --prefix)
      require_value "$1" "$#"
      INSTALL_DIR="${2%/}/bin"
      shift 2
      ;;
    --prefix=*)
      INSTALL_DIR="${1#*=}"
      INSTALL_DIR="${INSTALL_DIR%/}/bin"
      shift
      ;;
    --from-source)
      FROM_SOURCE=true
      shift
      ;;
    --skill-target)
      require_value "$1" "$#"
      SKILL_TARGET="$2"
      shift 2
      ;;
    --skill-target=*)
      SKILL_TARGET="${1#*=}"
      shift
      ;;
    --skill-dir)
      require_value "$1" "$#"
      SKILL_DIR="$2"
      shift 2
      ;;
    --skill-dir=*)
      SKILL_DIR="${1#*=}"
      shift
      ;;
    --no-skill)
      INSTALL_SKILL=false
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

detect_os() {
  case "$(uname -s)" in
    Darwin) printf 'darwin' ;;
    Linux)  printf 'linux' ;;
    *)      die "unsupported OS: $(uname -s) (Windows users: download mote-cli-*-windows-*.zip from GitHub Releases or run 'go install -tags cli github.com/${REPO}/cmd/mote@latest')" ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64)  printf 'amd64' ;;
    arm64|aarch64) printf 'arm64' ;;
    *)             die "unsupported architecture: $(uname -m)" ;;
  esac
}

sha256_file() {
  local file="$1"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${file}" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${file}" | awk '{print $1}'
  else
    die "neither shasum nor sha256sum is available for checksum verification"
  fi
}

download_file() {
  local url="$1"
  local dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "${url}" -o "${dest}"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "${dest}" "${url}"
  else
    die "curl or wget is required to download release artifacts"
  fi
}

resolve_latest_tag() {
  local api_url="https://api.github.com/repos/${REPO}/releases/latest"
  local tag=""
  if command -v curl >/dev/null 2>&1; then
    tag="$(curl -fsSL -H 'Accept: application/vnd.github+json' "${api_url}" \
      | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
      | head -n 1)"
  elif command -v wget >/dev/null 2>&1; then
    tag="$(wget -qO- "${api_url}" \
      | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
      | head -n 1)"
  fi
  if [[ -z "${tag}" ]]; then
    die "could not resolve latest release tag for ${REPO} (pass --version vX.Y.Z or --from-source)"
  fi
  printf '%s' "${tag}"
}

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/mote-cli-install.XXXXXX")"
cleanup() {
  rm -rf "${WORK_DIR}"
}
trap cleanup EXIT

mkdir -p "${INSTALL_DIR}"
INSTALL_DIR="$(cd "${INSTALL_DIR}" && pwd)"
TARGET_BIN="${INSTALL_DIR}/mote"

if [[ "${FROM_SOURCE}" == "true" ]]; then
  command -v go >/dev/null 2>&1 || die "go toolchain not found in PATH (required for --from-source)"

  # Detect whether we are running from a local Mote repository checkout.
  REPO_ROOT=""
  if [[ -n "${BASH_SOURCE[0]:-}" && -f "${BASH_SOURCE[0]}" ]]; then
    CANDIDATE_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
    if [[ -f "${CANDIDATE_ROOT}/go.mod" && -f "${CANDIDATE_ROOT}/cmd/mote/main.go" ]]; then
      REPO_ROOT="${CANDIDATE_ROOT}"
    fi
  fi
  if [[ -z "${REPO_ROOT}" && -f "./go.mod" && -f "./cmd/mote/main.go" ]]; then
    REPO_ROOT="$(pwd)"
  fi

  if [[ -n "${REPO_ROOT}" ]]; then
    SRC_VERSION="${VERSION}"
    if [[ "${SRC_VERSION}" == "latest" ]]; then
      SRC_VERSION="$(git -C "${REPO_ROOT}" describe --tags --always --dirty 2>/dev/null || echo "0.2.0-dev")"
    fi
    SRC_COMMIT="$(git -C "${REPO_ROOT}" rev-parse --short HEAD 2>/dev/null || echo "none")"
    LDFLAGS="-s -w -X main.version=${SRC_VERSION} -X main.commit=${SRC_COMMIT}"
    log "Building standalone Mote CLI from local checkout (${REPO_ROOT}, version=${SRC_VERSION})"
    (
      cd "${REPO_ROOT}"
      CGO_ENABLED=0 go build -tags cli -trimpath -ldflags "${LDFLAGS}" -o "${WORK_DIR}/mote" ./cmd/mote
    )
    install -m 0755 "${WORK_DIR}/mote" "${TARGET_BIN}"
  else
    MOD_REF="${VERSION}"
    if [[ "${MOD_REF}" == "latest" ]]; then
      MOD_REF="latest"
    fi
    log "Installing standalone Mote CLI via go install (github.com/${REPO}/cmd/mote@${MOD_REF})"
    CGO_ENABLED=0 GOBIN="${INSTALL_DIR}" go install -tags cli -trimpath "github.com/${REPO}/cmd/mote@${MOD_REF}"
  fi
else
  GOOS="$(detect_os)"
  GOARCH="$(detect_arch)"
  TAG="${VERSION}"
  if [[ "${TAG}" == "latest" ]]; then
    log "Resolving latest release from github.com/${REPO}..."
    TAG="$(resolve_latest_tag)"
  fi

  ARCHIVE_NAME="mote-cli-${TAG}-${GOOS}-${GOARCH}.tar.gz"
  BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
  ARCHIVE_PATH="${WORK_DIR}/${ARCHIVE_NAME}"
  SUMS_PATH="${WORK_DIR}/SHA256SUMS.txt"

  log "Downloading ${ARCHIVE_NAME}..."
  download_file "${BASE_URL}/${ARCHIVE_NAME}" "${ARCHIVE_PATH}"

  log "Verifying SHA-256 checksum..."
  download_file "${BASE_URL}/SHA256SUMS.txt" "${SUMS_PATH}"
  EXPECTED_SHA="$(awk -v name="${ARCHIVE_NAME}" '$2 == name || $2 == ("*" name) {print $1; exit}' "${SUMS_PATH}")"
  if [[ -z "${EXPECTED_SHA}" ]]; then
    die "checksum entry for ${ARCHIVE_NAME} not found in SHA256SUMS.txt"
  fi
  ACTUAL_SHA="$(sha256_file "${ARCHIVE_PATH}")"
  if [[ "${ACTUAL_SHA}" != "${EXPECTED_SHA}" ]]; then
    die "SHA-256 mismatch for ${ARCHIVE_NAME} (expected ${EXPECTED_SHA}, got ${ACTUAL_SHA})"
  fi

  EXTRACT_DIR="${WORK_DIR}/extract"
  mkdir -p "${EXTRACT_DIR}"
  tar -xzf "${ARCHIVE_PATH}" -C "${EXTRACT_DIR}"
  [[ -f "${EXTRACT_DIR}/mote" ]] || die "archive ${ARCHIVE_NAME} did not contain 'mote' binary"
  install -m 0755 "${EXTRACT_DIR}/mote" "${TARGET_BIN}"
fi

log "Installed binary: ${TARGET_BIN}"
log "Version: $("${TARGET_BIN}" --version)"

if [[ "${INSTALL_SKILL}" == "true" ]]; then
  if [[ -n "${SKILL_DIR}" ]]; then
    log "Installing bundled Mote Agent Skill to ${SKILL_DIR}..."
    "${TARGET_BIN}" skill install --dir "${SKILL_DIR}"
  else
    log "Installing bundled Mote Agent Skill (target: ${SKILL_TARGET})..."
    "${TARGET_BIN}" skill install --target "${SKILL_TARGET}"
  fi
else
  log "Skipping Agent Skill installation (--no-skill). Install later anytime with: mote skill install"
fi

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    printf '\nAdd Mote CLI to your PATH:\n  export PATH="%s:$PATH"\n' "${INSTALL_DIR}"
    ;;
esac
