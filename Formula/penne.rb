# Written by scripts/formula.sh on release. Do not edit.
class Penne < Formula
  desc "Review-first IDE for working with coding agents"
  homepage "https://github.com/lunguini/penne"
  url "https://github.com/lunguini/penne.git",
      tag:      "v0.0.16",
      revision: "6f54746683c66f3ffd18ab2e831fb9cae2ccd1c2"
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
