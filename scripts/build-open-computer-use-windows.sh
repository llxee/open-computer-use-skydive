#!/usr/bin/env bash

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
arch="arm64"
configuration="release"
out_dir="${repo_root}/dist/windows"

print_help() {
  cat <<'EOF'
Usage:
  scripts/build-open-computer-use-windows.sh [options]

Options:
  --arch arm64|amd64       Windows target architecture. Defaults to arm64.
  --configuration release  Reserved for parity with the macOS build script.
  --out-dir <dir>          Output directory. Defaults to dist/windows.
  -h, --help               Show help.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)
      arch="${2:?--arch requires a value}"
      shift 2
      ;;
    --configuration)
      configuration="${2:?--configuration requires a value}"
      shift 2
      ;;
    --out-dir)
      out_dir="$(cd "${repo_root}" && mkdir -p "$2" && cd "$2" && pwd)"
      shift 2
      ;;
    -h|--help)
      print_help
      exit 0
      ;;
    *)
      echo "Unknown argument: $1" >&2
      print_help >&2
      exit 1
      ;;
  esac
done

case "${arch}" in
  arm64|amd64) ;;
  *)
    echo "Unsupported Windows arch: ${arch}" >&2
    exit 1
    ;;
esac

version="$(node -e "console.log(require('./plugins/open-computer-use/.codex-plugin/plugin.json').version)")"
module_dir="${repo_root}/apps/OpenComputerUseWindows"
output_dir="${out_dir}/${arch}"
mkdir -p "${output_dir}"

(
  cd "${module_dir}"
  GOOS=windows GOARCH="${arch}" CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${version}" \
    -o "${output_dir}/open-computer-use.exe" \
    .
)

echo "Built ${configuration} Windows runtime: ${output_dir}/open-computer-use.exe"

case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*)
    if ! command -v pwsh >/dev/null 2>&1; then
      echo "pwsh is required on Windows to build ocu-native-helper.exe" >&2
      exit 1
    fi
    pwsh -NoProfile -File "${repo_root}/scripts/build-open-computer-use-native-windows.ps1" \
      -Arch "${arch}" \
      -OutputDir "${output_dir}"
    helper_path="${output_dir}/ocu-native-helper.exe"
    if [[ ! -f "${helper_path}" ]]; then
      echo "Native helper build did not produce ${helper_path}" >&2
      exit 1
    fi
    "${helper_path}" --version
    ;;
  *)
    echo "Skipping native helper build on $(uname -s); build it on Windows with scripts/build-open-computer-use-native-windows.ps1" >&2
    ;;
esac
