# Written by scripts/formula.sh on release. Do not edit.
class Penne < Formula
  desc "Review-first IDE for working with coding agents"
  homepage "https://github.com/lunguini/penne"
  url "https://github.com/lunguini/penne.git",
      tag:      "v0.0.13",
      revision: "815b4eddb9c1132c022051eb87654196a21094d1"
  license "MIT"
  head "https://github.com/lunguini/penne.git", branch: "main"

  depends_on "go" => :build

  def install
    ENV["GOWORK"] = "off"
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=#{version}"), "./cmd/penne"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/penne -version")
  end
end
