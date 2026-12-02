#!/bin/sh
# Writes the penne-cli Homebrew formula for a release: formula.sh v1.2.3
# <sha256 of the zip>. It installs the release's Penne.app inside
# Homebrew's prefix and links the penne command, for Macs where apps
# cannot be copied to /Applications.
set -eu
version=${1#v} sha=$2
cat <<RUBY
# Written by Penne's release workflow. Do not edit.
class PenneCli < Formula
  desc "Review-first IDE for working with coding agents, without /Applications"
  homepage "https://github.com/lunguini/penne"
  url "https://github.com/lunguini/penne/releases/download/v$version/Penne-$version.zip"
  sha256 "$sha"
  license "MIT"

  depends_on :macos
  depends_on "neurosnap/tap/zmx" # terminals as sessions that outlast Penne

  def install
    # The zip holds Penne.app alone, so Homebrew unpacks into the bundle.
    (prefix/"Penne.app").install Dir["*"]
    bin.install_symlink prefix/"Penne.app/Contents/MacOS/penne"
  end

  def caveats
    <<~EOS
      Penne.app stays in Homebrew's folder, not /Applications. Start it with
        penne [folder or file]
      or as an app, which reopens the last project:
        open #{opt_prefix}/Penne.app
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/penne -version")
  end
end
RUBY
