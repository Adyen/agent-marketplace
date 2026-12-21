class AgentMarketplace < Formula
  desc "Sync shared AI agent resources from Git-based or local registries"
  homepage "https://github.com/Adyen/agent-marketplace"
  version "5.2.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.1/agent-marketplace-v5.2.1-darwin-arm64", using: :nounzip
      sha256 "f2810ecc96ef19bc70922380d5212894a1d6d74c57b46a43e2d1c600ccc305fd"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.1/agent-marketplace-v5.2.1-darwin-amd64", using: :nounzip
      sha256 "d1e26118e918751351fd59fa8284a1c555a64635199105d8631d3b7e4b0e166f"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.1/agent-marketplace-v5.2.1-linux-arm64", using: :nounzip
      sha256 "541707b826647f927a15428d0964717aee5e79e6d751f9159e69e5d4c17330d4"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.1/agent-marketplace-v5.2.1-linux-amd64", using: :nounzip
      sha256 "0225600d1f09332a8a1ec6de04767ba6492c18e8c9d7e944d7cfc326b37dee2e"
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
    bin.install "agent-marketplace-v5.2.1-#{os}-#{arch}" => "agent-marketplace"
  end

  test do
    assert_equal "v5.2.1", shell_output("#{bin}/agent-marketplace --version").strip
  end
end
