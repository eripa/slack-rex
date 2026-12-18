#!/bin/sh
# slack-rex installer — downloads the latest (or requested) prebuilt binary from
# GitHub Releases, verifies its SHA-256 checksum, and installs it atomically.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/kvkenyon/slack-rex/main/install.sh | sh
#   SLACK_REX_VERSION=v0.2.0 INSTALL_DIR=~/.local/bin sh install.sh

set -eu

REPO="kvkenyon/slack-rex"
BIN_NAME="slack-rex"

say() {
  printf '%s\n' "$*"
}

err() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || err "required command not found: $1"
}

fetch() {
  url="$1"
  dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$url" -o "$dest"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$dest" "$url"
  else
    err "either curl or wget is required"
  fi
}

sha256_file() {
  file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  else
    err "sha256sum or shasum is required to verify checksums"
  fi
}

detect_os() {
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  case "$os" in
    darwin) printf 'darwin' ;;
    linux)  printf 'linux' ;;
    *)      err "unsupported operating system: $os (supported: darwin, linux)" ;;
  esac
}

detect_arch() {
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64)  printf 'amd64' ;;
    arm64|aarch64) printf 'arm64' ;;
    *)             err "unsupported architecture: $arch (supported: amd64, arm64)" ;;
  esac
}

resolve_version() {
  if [ -n "${SLACK_REX_VERSION:-}" ]; then
    case "$SLACK_REX_VERSION" in
      v*) printf '%s' "$SLACK_REX_VERSION" ;;
      *)  printf 'v%s' "$SLACK_REX_VERSION" ;;
    esac
    return
  fi
  api_tmp="$(mktemp)"
  fetch "https://api.github.com/repos/${REPO}/releases/latest" "$api_tmp"
  tag="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$api_tmp" | head -n1)"
  rm -f "$api_tmp"
  [ -n "$tag" ] || err "failed to determine latest release from GitHub"
  printf '%s' "$tag"
}

choose_install_dir() {
  if [ -n "${INSTALL_DIR:-}" ]; then
    printf '%s' "$INSTALL_DIR"
    return
  fi
  if [ -d "/usr/local/bin" ] && [ -w "/usr/local/bin" ]; then
    printf '/usr/local/bin'
  elif [ -d "/opt/homebrew/bin" ] && [ -w "/opt/homebrew/bin" ]; then
    printf '/opt/homebrew/bin'
  else
    printf '%s/.local/bin' "$HOME"
  fi
}

main() {
  need_cmd tar
  need_cmd awk
  need_cmd sed

  os="$(detect_os)"
  arch="$(detect_arch)"
  version="$(resolve_version)"
  install_dir="$(choose_install_dir)"

  asset="${BIN_NAME}_${version}_${os}_${arch}.tar.gz"
  base_url="https://github.com/${REPO}/releases/download/${version}"

  tmp_dir="$(mktemp -d)"
  trap 'rm -rf "$tmp_dir"' EXIT INT TERM

  say "Downloading ${BIN_NAME} ${version} (${os}/${arch})..."
  fetch "${base_url}/${asset}" "${tmp_dir}/${asset}"
  fetch "${base_url}/checksums.txt" "${tmp_dir}/checksums.txt"

  expected="$(awk -v f="$asset" '$2 == f {print $1}' "${tmp_dir}/checksums.txt" | head -n1)"
  [ -n "$expected" ] || err "checksum for ${asset} not found in checksums.txt"
  actual="$(sha256_file "${tmp_dir}/${asset}")"
  [ "$expected" = "$actual" ] || err "SHA-256 mismatch for ${asset} (expected ${expected}, got ${actual})"
  say "Verified SHA-256 checksum."

  tar -xzf "${tmp_dir}/${asset}" -C "$tmp_dir"
  [ -f "${tmp_dir}/${BIN_NAME}" ] || err "binary ${BIN_NAME} not found inside archive"

  mkdir -p "$install_dir"
  # Install via atomic rename so macOS code-signing never kills a running daemon/TUI.
  cp "${tmp_dir}/${BIN_NAME}" "${install_dir}/${BIN_NAME}.new"
  chmod 0755 "${install_dir}/${BIN_NAME}.new"
  mv "${install_dir}/${BIN_NAME}.new" "${install_dir}/${BIN_NAME}"

  say ""
  say "Installed ${BIN_NAME} ${version} -> ${install_dir}/${BIN_NAME}"
  case ":${PATH}:" in
    *":${install_dir}:"*) ;;
    *)
      say ""
      say "Add ${install_dir} to your PATH:"
      say "  export PATH=\"${install_dir}:\$PATH\""
      ;;
  esac
  say ""
  say "Next steps:"
  say "  1. Authenticate:   slack-rex auth"
  say "  2. Start daemon:   slack-rex service install"
  say "  3. Launch TUI:     slack-rex"
}

main "$@"
