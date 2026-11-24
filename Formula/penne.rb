# Written by scripts/formula.sh on release. Do not edit.
class Penne < Formula
  desc "Review-first IDE for working with coding agents"
  homepage "https://github.com/lunguini/penne"
  url "https://github.com/lunguini/penne.git",
      tag:      "v0.0.7",
      revision: "e19c5d9de206e4fc3b100980b0b1360a379850e1"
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
