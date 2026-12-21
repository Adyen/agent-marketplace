class AgentMarketplace < Formula
  desc "Sync shared AI agent resources from Git-based or local registries"
  homepage "https://github.com/Adyen/agent-marketplace"
  version "5.2.3"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.3/agent-marketplace-v5.2.3-darwin-arm64", using: :nounzip
      sha256 "c9ff11ee95ffb78647a7a9888e6a74969183807d0b3d96426f90853165be78e6"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.3/agent-marketplace-v5.2.3-darwin-amd64", using: :nounzip
      sha256 "c6d19db44f9bfee6ebdcdd49723f78cdd13e6e25f94e50da82e7d8d5fb32d6e7"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.3/agent-marketplace-v5.2.3-linux-arm64", using: :nounzip
      sha256 "8aeaadfc7bd0d72aa403db0a5d648d94c7d3ffa5d879cbc91953d51f073bc39c"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.3/agent-marketplace-v5.2.3-linux-amd64", using: :nounzip
      sha256 "eba038fa9bc4960a04ffaf9456b9c3b6343e7aa7624757aa9c2b3e72b95043f7"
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
    bin.install "agent-marketplace-v5.2.3-#{os}-#{arch}" => "agent-marketplace"
  end

  test do
    assert_equal "v5.2.3", shell_output("#{bin}/agent-marketplace --version").strip
  end
end
