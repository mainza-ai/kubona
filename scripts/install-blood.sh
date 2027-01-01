#!/usr/bin/env bash
# Install pinned Blood toolchain (anomalyco/blood v0.0.29) with mandatory SHA-256 verification.
# Installs into ${KUBONA_BLOOD_HOME:-$HOME/.local/share/kubona/blood/v0.0.29} (idempotent).
# Pass --print-bin to print the resolved `blood` executable path on stdout.
set -euo pipefail

BLOOD_VERSION="0.0.29"
INSTALL_BASE="${KUBONA_BLOOD_HOME:-$HOME/.local/share/kubona/blood/v${BLOOD_VERSION}}"
PRINT_BIN=0

for arg in "$@"; do
  case "$arg" in
    --print-bin) PRINT_BIN=1 ;;
    -h|--help)
      echo "Usage: $0 [--print-bin]"
      exit 0
      ;;
    *)
      echo "install-blood: unknown argument: $arg" >&2
      exit 2
      ;;
  esac
done

os_raw="$(uname -s)"
arch_raw="$(uname -m)"

case "${os_raw}:${arch_raw}" in
  Darwin:arm64)
    ASSET="blood-${BLOOD_VERSION}-macos-arm64.tar.gz"
    EXPECTED_SHA256="f9d08c66232ecf20ac9b57653e9556fd1f21e956e72cae2ba7cf829e303e7e86"
    ;;
  Linux:aarch64|Linux:arm64)
    ASSET="blood-${BLOOD_VERSION}-linux-arm64.tar.gz"
    EXPECTED_SHA256="7d89c373b932ae318c022644e7101fa9a2cd792ff293e76012c19abcc5b51025"
    ;;
  Linux:x86_64|Linux:amd64)
    ASSET="blood-${BLOOD_VERSION}-linux-x86_64.tar.gz"
    EXPECTED_SHA256="9b79537d6096747979ea1d63d92a14aacd4a041ab8e1b4c6e8e74329ab421083"
    ;;
  *)
    echo "install-blood: unsupported host platform ${os_raw}/${arch_raw} (supported: macOS arm64, Linux arm64/x86_64)" >&2
    exit 1
    ;;
esac

BIN_PATH="${INSTALL_BASE}/bin/blood"
if [ ! -x "${BIN_PATH}" ] && [ -x "${INSTALL_BASE}/blood" ]; then
  BIN_PATH="${INSTALL_BASE}/blood"
fi

if [ -x "${BIN_PATH}" ] && "${BIN_PATH}" --version 2>/dev/null | grep -q "blood ${BLOOD_VERSION}"; then
  if [ "${PRINT_BIN}" -eq 1 ]; then
    echo "${BIN_PATH}"
  else
    echo "blood ${BLOOD_VERSION} already installed at ${BIN_PATH}"
  fi
  exit 0
fi

URL="https://github.com/anomalyco/blood/releases/download/v${BLOOD_VERSION}/${ASSET}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

ARCHIVE="${TMP_DIR}/${ASSET}"
echo "Downloading ${URL}..." >&2
curl -fsSL --retry 3 --retry-delay 2 -o "${ARCHIVE}" "${URL}"

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL_SHA256="$(sha256sum "${ARCHIVE}" | awk '{print $1}')"
else
  ACTUAL_SHA256="$(shasum -a 256 "${ARCHIVE}" | awk '{print $1}')"
fi

if [ "${ACTUAL_SHA256}" != "${EXPECTED_SHA256}" ]; then
  echo "install-blood: SHA-256 mismatch for ${ASSET}!" >&2
  echo "  expected: ${EXPECTED_SHA256}" >&2
  echo "  actual:   ${ACTUAL_SHA256}" >&2
  exit 1
fi

mkdir -p "${INSTALL_BASE}"
tar -xzf "${ARCHIVE}" -C "${INSTALL_BASE}"

if [ -x "${INSTALL_BASE}/bin/blood" ]; then
  BIN_PATH="${INSTALL_BASE}/bin/blood"
elif [ -x "${INSTALL_BASE}/blood" ]; then
  BIN_PATH="${INSTALL_BASE}/blood"
else
  BIN_PATH="$(find "${INSTALL_BASE}" -maxdepth 3 -type f -name blood -perm -u+x | head -n 1 || true)"
fi

if [ -z "${BIN_PATH}" ] || [ ! -x "${BIN_PATH}" ]; then
  echo "install-blood: failed to locate blood executable inside ${INSTALL_BASE}" >&2
  exit 1
fi

"${BIN_PATH}" --version >&2

if [ "${PRINT_BIN}" -eq 1 ]; then
  echo "${BIN_PATH}"
else
  echo "Installed blood ${BLOOD_VERSION} -> ${BIN_PATH}"
fi
