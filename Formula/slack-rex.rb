class SlackRex < Formula
  desc "Fast, multi-workspace Slack terminal client and AI-agent bridge"
  homepage "https://github.com/kvkenyon/slack-rex"
  version "0.2.0"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/kvkenyon/slack-rex/releases/download/v0.2.0/slack-rex_v0.2.0_darwin_arm64.tar.gz"
      sha256 "8d8a772fada1aa9a6cedc08a99df1a8b0956ed44844d834b829d761f676ad6f8"
    else
      url "https://github.com/kvkenyon/slack-rex/releases/download/v0.2.0/slack-rex_v0.2.0_darwin_amd64.tar.gz"
      sha256 "b5517e74075ff236cdb37fb29460670fd284e5063b762b60748485779ec4af52"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/kvkenyon/slack-rex/releases/download/v0.2.0/slack-rex_v0.2.0_linux_arm64.tar.gz"
      sha256 "e815ca0f4929d00aaf66ebc5a964ad81b01f53922bf8b805189c0970368708b2"
    else
      url "https://github.com/kvkenyon/slack-rex/releases/download/v0.2.0/slack-rex_v0.2.0_linux_amd64.tar.gz"
      sha256 "fb03992d60476af591dae3fc63324f913eadc4c4aa95f24293558403ce045cb6"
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

      To run the background daemon via Homebrew services (or `slack-rex service install`):
        brew services start slack-rex

      Then launch the TUI in any terminal:
        slack-rex
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/slack-rex version")
  end
end
