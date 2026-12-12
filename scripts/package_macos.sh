#!/usr/bin/env bash
#
# package_macos.sh — Build and package Mote for macOS (.app bundle, .dmg, .tar.gz, SHA-256).
#
# Mote (mygo + modernc.org/sqlite) is 100% pure-Go (CGO_ENABLED=0), so both
# arm64 (Apple Silicon) and amd64 (Intel) macOS binaries cross-compile cleanly
# on any macOS host without an external C toolchain.
#
# Usage:
#   ./scripts/package_macos.sh [options]
#
# Options:
#   --version <ver>       Release version injected into main.version and Info.plist
#                         (default: exact git tag, or "0.0.1-dev")
#   --commit <sha>        Short commit SHA injected into main.commit
#                         (default: git rev-parse --short HEAD, or "none")
#   --arch <arm64|amd64>  Target macOS architecture (default: host `go env GOARCH`)
#   --out-dir <dir>       Output directory for packaged artifacts (default: dist)
#   --skip-dmg            Build Mote.app and .tar.gz only; skip .dmg creation
#   --notarize            Submit .dmg to Apple notary service and staple ticket
#   --skip-notarize       Skip Apple notarization even if credentials are set
#   -h, --help            Show this help message and exit
#
# Environment Variables:
#   APPLE_SIGNING_IDENTITY       Optional Developer ID Application signing identity.
#                                When set (and not "-"), signs Mote.app with hardened
#                                runtime + timestamp (and signs the .dmg). When unset
#                                or "-", performs ad-hoc signing (`codesign --sign -`).
#   APPLE_ID                     Optional Apple ID email for notarization.
#   APPLE_TEAM_ID                Optional Apple Developer Team ID for notarization.
#   APPLE_APP_SPECIFIC_PASSWORD  Optional app-specific password for notarization.
#                                When all three notarization variables AND a real
#                                APPLE_SIGNING_IDENTITY are set (and --skip-notarize
#                                is not passed), the .dmg is automatically submitted
#                                via notarytool and stapled.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
CALLER_PWD="$(pwd)"

APP_NAME="Mote"
BINARY_NAME="mote"
BUNDLE_ID="io.github.lynrando.mote"
MIN_MACOS_VERSION="13.0"
ICON_SOURCE="${REPO_ROOT}/build/icons/AppIcon.icns"

VERSION=""
COMMIT=""
ARCH=""
OUT_DIR="dist"
SKIP_DMG=false
NOTARIZE_MODE="auto"

usage() {
  cat <<'EOF'
Usage: scripts/package_macos.sh [options]

Build and package Mote for macOS (.app bundle, drag-to-Applications .dmg,
standalone CLI/desktop .tar.gz archive, and SHA-256 checksums).

Options:
  --version <ver>       Release version (default: exact git tag, or "0.0.1-dev")
  --commit <sha>        Git commit SHA (default: git rev-parse --short HEAD)
  --arch <arm64|amd64>  Target GOARCH (default: host `go env GOARCH`)
  --out-dir <dir>       Output directory (default: dist)
  --skip-dmg            Skip creating the .dmg disk image
  --notarize            Require Apple notarization and stapling of the .dmg
  --skip-notarize       Skip Apple notarization even when credentials are set
  -h, --help            Show this help text

Environment:
  APPLE_SIGNING_IDENTITY       Optional Apple Developer ID signing identity.
                               Defaults to ad-hoc signing (`codesign --sign -`).
  APPLE_ID                     Apple ID email for `xcrun notarytool`.
  APPLE_TEAM_ID                Apple Developer Team ID for `xcrun notarytool`.
  APPLE_APP_SPECIFIC_PASSWORD  App-specific password for `xcrun notarytool`.
EOF
}

log() {
  printf '[package_macos] %s\n' "$*"
}

warn() {
  printf '[package_macos] WARNING: %s\n' "$*" >&2
}

die() {
  printf '[package_macos] ERROR: %s\n' "$*" >&2
  exit 1
}

require_value() {
  local flag="$1"
  local remaining="$2"
  if [[ "${remaining}" -lt 2 ]]; then
    die "missing value for ${flag} (run with --help for usage)"
  fi
}

xml_escape() {
  local s="$1"
  s="${s//&/&amp;}"
  s="${s//</&lt;}"
  s="${s//>/&gt;}"
  s="${s//\"/&quot;}"
  s="${s//\'/&apos;}"
  printf '%s' "${s}"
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
    --out-dir)
      require_value "$1" "$#"
      OUT_DIR="$2"
      shift 2
      ;;
    --out-dir=*)
      OUT_DIR="${1#*=}"
      shift
      ;;
    --skip-dmg)
      SKIP_DMG=true
      shift
      ;;
    --notarize)
      NOTARIZE_MODE="force"
      shift
      ;;
    --skip-notarize)
      NOTARIZE_MODE="skip"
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

command -v go >/dev/null 2>&1 || die "go toolchain not found in PATH"

if [[ -z "${VERSION}" ]]; then
  VERSION="$(git -C "${REPO_ROOT}" describe --tags --exact-match 2>/dev/null || echo "0.0.1-dev")"
fi

if [[ -z "${COMMIT}" ]]; then
  COMMIT="$(git -C "${REPO_ROOT}" rev-parse --short HEAD 2>/dev/null || echo "none")"
fi

if [[ -z "${ARCH}" ]]; then
  ARCH="$(go env GOARCH)"
fi

case "${ARCH}" in
  arm64|amd64) ;;
  *)
    die "unsupported --arch '${ARCH}'; expected 'arm64' or 'amd64'"
    ;;
esac

if [[ -z "${VERSION}" || "${VERSION}" == */* ]]; then
  die "invalid --version '${VERSION}'"
fi

if [[ ! -f "${ICON_SOURCE}" ]]; then
  die "missing application icon at ${ICON_SOURCE}"
fi

HAS_DEVELOPER_ID_SIGNING=false
if [[ -n "${APPLE_SIGNING_IDENTITY:-}" && "${APPLE_SIGNING_IDENTITY}" != "-" ]]; then
  HAS_DEVELOPER_ID_SIGNING=true
fi

if [[ "${NOTARIZE_MODE}" == "force" ]]; then
  if [[ "${SKIP_DMG}" == "true" ]]; then
    die "--notarize cannot be combined with --skip-dmg (no .dmg image to notarize)"
  fi
  if [[ "${HAS_DEVELOPER_ID_SIGNING}" != "true" ]]; then
    die "--notarize requires APPLE_SIGNING_IDENTITY to be set to a valid Developer ID Application identity (ad-hoc signed builds cannot be notarized)"
  fi
  if [[ -z "${APPLE_ID:-}" || -z "${APPLE_TEAM_ID:-}" || -z "${APPLE_APP_SPECIFIC_PASSWORD:-}" ]]; then
    die "--notarize requires APPLE_ID, APPLE_TEAM_ID, and APPLE_APP_SPECIFIC_PASSWORD environment variables"
  fi
fi

# Resolve OUT_DIR relative to caller's working directory so relative paths behave predictably.
if [[ "${OUT_DIR}" != /* ]]; then
  OUT_DIR="${CALLER_PWD}/${OUT_DIR}"
fi
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"

SHORT_VERSION="${VERSION#v}"
if [[ -z "${SHORT_VERSION}" ]]; then
  SHORT_VERSION="0.0.0"
fi
BUNDLE_VERSION="${SHORT_VERSION}"

SHORT_VERSION_XML="$(xml_escape "${SHORT_VERSION}")"
BUNDLE_VERSION_XML="$(xml_escape "${BUNDLE_VERSION}")"

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/mote-package-macos.XXXXXX")"
cleanup() {
  rm -rf "${WORK_DIR}"
}
trap cleanup EXIT

# 1. Build pure-Go macOS binary with embedded version & commit metadata.
STAGED_BIN="${WORK_DIR}/${BINARY_NAME}"
LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}"

log "Building ./cmd/mote for darwin/${ARCH} (version=${VERSION}, commit=${COMMIT})"
(
  cd "${REPO_ROOT}"
  CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" go build \
    -trimpath \
    -ldflags "${LDFLAGS}" \
    -o "${STAGED_BIN}" \
    ./cmd/mote
)
chmod 0755 "${STAGED_BIN}"

# 2. Assemble Mote.app bundle.
APP_BUNDLE="${OUT_DIR}/${APP_NAME}.app"
CONTENTS_DIR="${APP_BUNDLE}/Contents"
MACOS_DIR="${CONTENTS_DIR}/MacOS"
RESOURCES_DIR="${CONTENTS_DIR}/Resources"
INFO_PLIST="${CONTENTS_DIR}/Info.plist"

log "Assembling ${APP_BUNDLE}"
rm -rf "${APP_BUNDLE}"
mkdir -p "${MACOS_DIR}" "${RESOURCES_DIR}"

cp "${STAGED_BIN}" "${MACOS_DIR}/${BINARY_NAME}"
chmod 0755 "${MACOS_DIR}/${BINARY_NAME}"
cp "${ICON_SOURCE}" "${RESOURCES_DIR}/AppIcon.icns"
printf 'APPL????' > "${CONTENTS_DIR}/PkgInfo"

cat > "${INFO_PLIST}" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleDisplayName</key>
	<string>${APP_NAME}</string>
	<key>CFBundleExecutable</key>
	<string>${BINARY_NAME}</string>
	<key>CFBundleIconFile</key>
	<string>AppIcon</string>
	<key>CFBundleIdentifier</key>
	<string>${BUNDLE_ID}</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>${APP_NAME}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${SHORT_VERSION_XML}</string>
	<key>CFBundleSignature</key>
	<string>????</string>
	<key>CFBundleVersion</key>
	<string>${BUNDLE_VERSION_XML}</string>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.productivity</string>
	<key>LSMinimumSystemVersion</key>
	<string>${MIN_MACOS_VERSION}</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSHumanReadableCopyright</key>
	<string>Copyright © 2026 Lynran. All rights reserved.</string>
	<key>NSPrincipalClass</key>
	<string>NSApplication</string>
	<key>NSSupportsAutomaticGraphicsSwitching</key>
	<true/>
	<key>CFBundleURLTypes</key>
	<array>
		<dict>
			<key>CFBundleURLName</key>
			<string>${BUNDLE_ID}.url</string>
			<key>CFBundleTypeRole</key>
			<string>Editor</string>
			<key>CFBundleURLSchemes</key>
			<array>
				<string>mote</string>
			</array>
		</dict>
	</array>
	<key>CFBundleDocumentTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeName</key>
			<string>Markdown Document</string>
			<key>CFBundleTypeRole</key>
			<string>Editor</string>
			<key>LSHandlerRank</key>
			<string>Alternate</string>
			<key>LSItemContentTypes</key>
			<array>
				<string>net.daringfireball.markdown</string>
			</array>
			<key>CFBundleTypeExtensions</key>
			<array>
				<string>md</string>
				<string>markdown</string>
				<string>mdown</string>
				<string>mkd</string>
			</array>
			<key>CFBundleTypeMIMETypes</key>
			<array>
				<string>text/markdown</string>
			</array>
		</dict>
	</array>
	<key>UTImportedTypeDeclarations</key>
	<array>
		<dict>
			<key>UTTypeIdentifier</key>
			<string>net.daringfireball.markdown</string>
			<key>UTTypeDescription</key>
			<string>Markdown Document</string>
			<key>UTTypeConformsTo</key>
			<array>
				<string>public.plain-text</string>
			</array>
			<key>UTTypeTagSpecification</key>
			<dict>
				<key>public.filename-extension</key>
				<array>
					<string>md</string>
					<string>markdown</string>
					<string>mdown</string>
					<string>mkd</string>
				</array>
				<key>public.mime-type</key>
				<array>
					<string>text/markdown</string>
				</array>
			</dict>
		</dict>
	</array>
</dict>
</plist>
EOF

# 3. Validate Info.plist syntax.
if command -v plutil >/dev/null 2>&1; then
  log "Validating Info.plist with plutil"
  plutil -lint "${INFO_PLIST}"
elif [[ "$(uname -s)" == "Darwin" ]]; then
  die "plutil is required on macOS to validate Info.plist"
else
  log "Skipping plutil validation (non-macOS host)"
fi

# 4. Codesign Mote.app (Developer ID when APPLE_SIGNING_IDENTITY is set, else ad-hoc).
if command -v codesign >/dev/null 2>&1; then
  if [[ "${HAS_DEVELOPER_ID_SIGNING}" == "true" ]]; then
    log "Signing ${APP_BUNDLE} with identity '${APPLE_SIGNING_IDENTITY}'"
    codesign --force --deep --options runtime --timestamp --sign "${APPLE_SIGNING_IDENTITY}" "${APP_BUNDLE}"
  else
    log "Ad-hoc signing ${APP_BUNDLE}"
    codesign --force --deep --sign - "${APP_BUNDLE}"
  fi
  codesign --verify --deep --strict "${APP_BUNDLE}"
else
  log "Skipping codesign (codesign tool not available)"
fi

ARTIFACT_FILES=()

# 5. Package drag-to-Applications .dmg disk image.
DMG_NAME="${APP_NAME}-${VERSION}-darwin-${ARCH}.dmg"
DMG_PATH="${OUT_DIR}/${DMG_NAME}"
if [[ "${SKIP_DMG}" == "false" ]]; then
  command -v hdiutil >/dev/null 2>&1 || die "hdiutil is required to build .dmg images (pass --skip-dmg on non-macOS hosts)"
  DMG_STAGE="${WORK_DIR}/dmg"
  mkdir -p "${DMG_STAGE}"
  if command -v ditto >/dev/null 2>&1; then
    ditto "${APP_BUNDLE}" "${DMG_STAGE}/${APP_NAME}.app"
  else
    cp -a "${APP_BUNDLE}" "${DMG_STAGE}/${APP_NAME}.app"
  fi
  ln -s /Applications "${DMG_STAGE}/Applications"

  rm -f "${DMG_PATH}"
  log "Creating ${DMG_PATH}"
  hdiutil create \
    -volname "${APP_NAME}" \
    -srcfolder "${DMG_STAGE}" \
    -ov \
    -format UDZO \
    "${DMG_PATH}"

  if [[ "${HAS_DEVELOPER_ID_SIGNING}" == "true" ]] && command -v codesign >/dev/null 2>&1; then
    log "Signing ${DMG_PATH}"
    codesign --force --timestamp --sign "${APPLE_SIGNING_IDENTITY}" "${DMG_PATH}"
  fi
  ARTIFACT_FILES+=("${DMG_NAME}")
else
  log "Skipping .dmg creation (--skip-dmg)"
fi

# 5b. Optional Apple Notarization & Stapling (runs before SHA-256 checksums are computed).
SHOULD_NOTARIZE=false
if [[ "${SKIP_DMG}" == "true" ]]; then
  if [[ "${NOTARIZE_MODE}" == "force" ]]; then
    die "--notarize cannot be combined with --skip-dmg (no .dmg image to notarize)"
  fi
  log "Skipping Apple notarization (--skip-dmg)"
elif [[ "${NOTARIZE_MODE}" == "skip" ]]; then
  log "Skipping Apple notarization (--skip-notarize)"
elif [[ "${NOTARIZE_MODE}" == "force" ]]; then
  if [[ "${HAS_DEVELOPER_ID_SIGNING}" != "true" ]]; then
    die "--notarize requires APPLE_SIGNING_IDENTITY to be set to a valid Developer ID Application identity (ad-hoc signed builds cannot be notarized)"
  fi
  if [[ -z "${APPLE_ID:-}" || -z "${APPLE_TEAM_ID:-}" || -z "${APPLE_APP_SPECIFIC_PASSWORD:-}" ]]; then
    die "--notarize requires APPLE_ID, APPLE_TEAM_ID, and APPLE_APP_SPECIFIC_PASSWORD environment variables"
  fi
  SHOULD_NOTARIZE=true
elif [[ -n "${APPLE_ID:-}" && -n "${APPLE_TEAM_ID:-}" && -n "${APPLE_APP_SPECIFIC_PASSWORD:-}" ]]; then
  if [[ "${HAS_DEVELOPER_ID_SIGNING}" != "true" ]]; then
    warn "Skipping Apple notarization: APPLE_SIGNING_IDENTITY is not configured (ad-hoc signed builds cannot be notarized)"
  else
    SHOULD_NOTARIZE=true
  fi
else
  log "Skipping Apple notarization (APPLE_ID, APPLE_TEAM_ID, and APPLE_APP_SPECIFIC_PASSWORD not configured)"
fi

if [[ "${SHOULD_NOTARIZE}" == "true" ]]; then
  command -v xcrun >/dev/null 2>&1 || die "xcrun is required for Apple notarization"
  log "Submitting ${DMG_PATH} to Apple notary service (team=${APPLE_TEAM_ID})"
  xcrun notarytool submit "$DMG_PATH" --apple-id "$APPLE_ID" --team-id "$APPLE_TEAM_ID" --password "$APPLE_APP_SPECIFIC_PASSWORD" --wait
  log "Stapling notarization ticket to ${DMG_PATH}"
  xcrun stapler staple "$DMG_PATH"
fi

# 6. Package standalone CLI/desktop archive (.tar.gz).
TAR_NAME="${BINARY_NAME}-${VERSION}-darwin-${ARCH}.tar.gz"
TAR_PATH="${OUT_DIR}/${TAR_NAME}"
TAR_STAGE="${WORK_DIR}/tar"
mkdir -p "${TAR_STAGE}"
cp "${STAGED_BIN}" "${TAR_STAGE}/${BINARY_NAME}"
chmod 0755 "${TAR_STAGE}/${BINARY_NAME}"

TAR_ENTRIES=("${BINARY_NAME}")
for doc in README.md LICENSE; do
  if [[ -f "${REPO_ROOT}/${doc}" ]]; then
    cp "${REPO_ROOT}/${doc}" "${TAR_STAGE}/${doc}"
    TAR_ENTRIES+=("${doc}")
  fi
done

log "Creating ${TAR_PATH}"
rm -f "${TAR_PATH}"
COPYFILE_DISABLE=1 tar -czf "${TAR_PATH}" -C "${TAR_STAGE}" "${TAR_ENTRIES[@]}"
ARTIFACT_FILES+=("${TAR_NAME}")

# 7. Write SHA-256 checksums for generated release artifacts.
CHECKSUM_NAME="SHA256SUMS-darwin-${ARCH}.txt"
CHECKSUM_PATH="${OUT_DIR}/${CHECKSUM_NAME}"

log "Writing SHA-256 checksums to ${CHECKSUM_PATH}"
(
  cd "${OUT_DIR}"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${ARTIFACT_FILES[@]}" > "${CHECKSUM_NAME}"
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${ARTIFACT_FILES[@]}" > "${CHECKSUM_NAME}"
  else
    die "neither shasum nor sha256sum is available"
  fi
)

log "Done! Packaged artifacts in ${OUT_DIR}:"
log "  - ${APP_BUNDLE}"
if [[ "${SKIP_DMG}" == "false" ]]; then
  log "  - ${DMG_PATH}"
fi
log "  - ${TAR_PATH}"
log "  - ${CHECKSUM_PATH}"
