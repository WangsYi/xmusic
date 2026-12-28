#!/usr/bin/env bash
set -euo pipefail

TARGET="${1:-current}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
OUT_DIR="${REPO_ROOT}/build/desktop"
mkdir -p "${OUT_DIR}"

case "${TARGET}" in
  current)
    TARGETS=("$(go env GOOS)/$(go env GOARCH)")
    ;;
  all)
    TARGETS=(
      "windows/amd64"
      "windows/arm64"
      "darwin/arm64"
      "darwin/amd64"
      "linux/amd64"
      "linux/arm64"
    )
    ;;
  *)
    TARGETS=("${TARGET}")
    ;;
esac

cd "${REPO_ROOT}"
for t in "${TARGETS[@]}"; do
  GOOS="${t%/*}"
  GOARCH="${t#*/}"
  EXT=""
  LDFLAGS="-s -w"
  if [[ "${GOOS}" == "windows" ]]; then
    EXT=".exe"
    LDFLAGS="-s -w -H=windowsgui"
  fi

  OUT_FILE="${OUT_DIR}/xmusic-desktop-${GOOS}-${GOARCH}${EXT}"
  echo "==> Building ${GOOS}/${GOARCH} -> ${OUT_FILE} (CGO_ENABLED=0, -tags mygo_nowebview)"
  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -tags mygo_nowebview -trimpath -ldflags "${LDFLAGS}" -o "${OUT_FILE}" ./cmd/xmusic-desktop
done

echo "==> Native desktop build complete: ${OUT_DIR}"
