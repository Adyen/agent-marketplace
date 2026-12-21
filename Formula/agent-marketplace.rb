class AgentMarketplace < Formula
  desc "Sync shared AI agent resources from Git-based or local registries"
  homepage "https://github.com/Adyen/agent-marketplace"
  version "5.2.2"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.2/agent-marketplace-v5.2.2-darwin-arm64", using: :nounzip
      sha256 "6af42f062a6d9c79e7d374f5f492d119eec37ec1fc3894622782445bdaef2fbc"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.2/agent-marketplace-v5.2.2-darwin-amd64", using: :nounzip
      sha256 "2db4bbeb0c5af81f272f9de437d413c16fe59d77705e8ef019a1a4312ea31020"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.2/agent-marketplace-v5.2.2-linux-arm64", using: :nounzip
      sha256 "5f6bfa4cfc484cb00bf83e6c960580bfbb2a6a8c63316c18a5eb8301506cc55b"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.2/agent-marketplace-v5.2.2-linux-amd64", using: :nounzip
      sha256 "66fa986e1d205078aeaf04a13620a0160ed961bce6064c19f7d06b86a505899c"
    end
  end

  depends_on "git"

  def install
    arch = case Hardware::CPU.arch
    when :arm64, :aarch64 then "arm64"
    when :x86_64 then "amd64"
    else
      odie "agent-marketplace supports only arm64 and x86_64 CPUs"
    end
    os = if OS.mac?
      "darwin"
    elsif OS.linux?
      "linux"
    else
      odie "agent-marketplace supports only macOS and Linux"
    end
    bin.install "agent-marketplace-v5.2.2-#{os}-#{arch}" => "agent-marketplace"
  end

  test do
    assert_equal "v5.2.2", shell_output("#{bin}/agent-marketplace --version").strip
  end
end
