class AgentMarketplace < Formula
  desc "Sync shared AI agent resources from Git-based or local registries"
  homepage "https://github.com/Adyen/agent-marketplace"
  version "5.2.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.0/agent-marketplace-v5.2.0-darwin-arm64", using: :nounzip
      sha256 "42cc46f8ed12c5c1a938c934533f90763f9505898cb0f79fb04ab972b8c233c1"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.0/agent-marketplace-v5.2.0-darwin-amd64", using: :nounzip
      sha256 "fa12ff75ce948f2f468d084de86b7310802d762211b2bad3df14b69f34ade136"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.0/agent-marketplace-v5.2.0-linux-arm64", using: :nounzip
      sha256 "7ca76097a4691a08941238fb7e4d07a8a3b03128a8de32eef3738b64c3b745da"
    end
    on_intel do
      url "https://github.com/Adyen/agent-marketplace/releases/download/v5.2.0/agent-marketplace-v5.2.0-linux-amd64", using: :nounzip
      sha256 "17e2db04fe2a5fd51a08b2f56790a277ef6d544530094197b57a30982c8d5eeb"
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
    bin.install "agent-marketplace-v5.2.0-#{os}-#{arch}" => "agent-marketplace"
  end

  test do
    assert_equal "v5.2.0", shell_output("#{bin}/agent-marketplace --version").strip
  end
end
