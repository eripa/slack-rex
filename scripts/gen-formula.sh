#!/bin/sh
# Generates Formula/slack-rex.rb from a release tag and dist/checksums.txt.
# Usage: scripts/gen-formula.sh v0.3.0 dist/checksums.txt [output_path]

set -eu

TAG="${1:?release tag required (e.g. v0.3.0)}"
CHECKSUMS="${2:?checksums.txt path required}"
OUT="${3:-Formula/slack-rex.rb}"

VER="${TAG#v}"
sha_for() {
  awk -v f="slack-rex_${TAG}_${1}.tar.gz" '$2 == f {print $1}' "$CHECKSUMS" | head -n1
}

DARWIN_ARM64="$(sha_for darwin_arm64)"
DARWIN_AMD64="$(sha_for darwin_amd64)"
LINUX_ARM64="$(sha_for linux_arm64)"
LINUX_AMD64="$(sha_for linux_amd64)"

mkdir -p "$(dirname "$OUT")"
cat > "$OUT" <<EOF
class SlackRex < Formula
  desc "Fast, multi-workspace Slack terminal client and AI-agent bridge"
  homepage "https://github.com/kvkenyon/slack-rex"
  version "${VER}"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/kvkenyon/slack-rex/releases/download/${TAG}/slack-rex_${TAG}_darwin_arm64.tar.gz"
      sha256 "${DARWIN_ARM64}"
    else
      url "https://github.com/kvkenyon/slack-rex/releases/download/${TAG}/slack-rex_${TAG}_darwin_amd64.tar.gz"
      sha256 "${DARWIN_AMD64}"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/kvkenyon/slack-rex/releases/download/${TAG}/slack-rex_${TAG}_linux_arm64.tar.gz"
      sha256 "${LINUX_ARM64}"
    else
      url "https://github.com/kvkenyon/slack-rex/releases/download/${TAG}/slack-rex_${TAG}_linux_amd64.tar.gz"
      sha256 "${LINUX_AMD64}"
    end
  end

  def install
    bin.install "slack-rex"
  end

  service do
    run [opt_bin/"slack-rex", "daemon", "--auto-update"]
    keep_alive true
    log_path var/"log/slack-rex.log"
    error_log_path var/"log/slack-rex.log"
  end

  def caveats
    <<~EOS
      To authenticate a Slack workspace:
        slack-rex auth

      To run the background daemon via Homebrew services (or \`slack-rex service install\`):
        brew services start slack-rex

      Then launch the TUI in any terminal:
        slack-rex
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/slack-rex version")
  end
end
EOF
