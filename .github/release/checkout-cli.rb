# Generated from .github/release/checkout-cli.rb in habbo656/checkout-cli at each release. Change it there.
class CheckoutCli < Formula
  desc "Check out and update many GitHub and GitLab repositories in the terminal"
  homepage "https://github.com/habbo656/checkout-cli"
  version "@version@"
  license :cannot_represent # PolyForm Internal Use 1.0.0 with an additional permission

  on_macos do
    on_arm do
      url "https://github.com/habbo656/checkout-cli/releases/download/v@version@/checkout-cli_@version@_darwin_arm64.tar.gz"
      sha256 "@darwin_arm64@"
    end
    on_intel do
      url "https://github.com/habbo656/checkout-cli/releases/download/v@version@/checkout-cli_@version@_darwin_amd64.tar.gz"
      sha256 "@darwin_amd64@"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/habbo656/checkout-cli/releases/download/v@version@/checkout-cli_@version@_linux_arm64.tar.gz"
      sha256 "@linux_arm64@"
    end
    on_intel do
      url "https://github.com/habbo656/checkout-cli/releases/download/v@version@/checkout-cli_@version@_linux_amd64.tar.gz"
      sha256 "@linux_amd64@"
    end
  end

  def install
    bin.install "checkout"
    prefix.install "THIRD_PARTY_LICENSES.txt"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/checkout --version")
  end
end
