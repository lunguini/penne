#!/bin/sh
# Writes the Homebrew formula for a release: formula.sh v1.2.3 <commit>.
set -eu
tag=$1 rev=$2
cat <<RUBY
# Written by scripts/formula.sh on release. Do not edit.
class Penne < Formula
  desc "Review-first IDE for working with coding agents"
  homepage "https://github.com/lunguini/penne"
  url "https://github.com/lunguini/penne.git",
      tag:      "$tag",
      revision: "$rev"
  license "MIT"
  head "https://github.com/lunguini/penne.git", branch: "main"

  depends_on "go" => :build
  depends_on "neurosnap/tap/zmx" # terminals as sessions that outlast Penne

  def install
    ENV["GOWORK"] = "off"
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=#{version}"), "./cmd/penne"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/penne -version")
  end
end
RUBY
