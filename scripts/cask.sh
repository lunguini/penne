#!/bin/sh
# Writes the Homebrew cask for a release: cask.sh v1.2.3 <sha256 of the zip>.
set -eu
version=${1#v} sha=$2
cat <<RUBY
# Written by Penne's release workflow. Do not edit.
cask "penne" do
  version "$version"
  sha256 "$sha"

  url "https://github.com/lunguini/penne-releases/releases/download/v#{version}/Penne-#{version}.zip"
  name "Penne"
  desc "Review-first IDE for working with coding agents"
  homepage "https://github.com/lunguini/penne-releases"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on macos: ">= :monterey"
  depends_on formula: "neurosnap/tap/zmx" # terminals as sessions that outlast Penne

  app "Penne.app"
  binary "#{appdir}/Penne.app/Contents/MacOS/penne"

  # Signed ad hoc, not notarized: let it open without a Gatekeeper prompt.
  postflight do
    system_command "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "#{appdir}/Penne.app"]
  end

  zap trash: [
    "~/Library/Application Support/Penne",
    "~/Library/Preferences/com.adrianlungu.penne.plist",
    "~/Library/Saved Application State/com.adrianlungu.penne.savedState",
  ]
end
RUBY
