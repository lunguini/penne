#!/bin/sh
# Builds Penne.app for a release: app.sh v1.2.3 <out-dir>.
#
# The app is universal (Apple silicon and Intel), its icon is drawn from
# assets/logo.svg (needs rsvg-convert: brew install librsvg), and it is
# signed ad hoc, not notarized: the cask clears the quarantine flag. Writes
# <out-dir>/Penne.app and <out-dir>/Penne-<version>.zip.
set -eu
tag=$1 out=$2
version=${tag#v}
root=$(cd "$(dirname "$0")/.." && pwd)
app="$out/Penne.app"
work=$(mktemp -d "${TMPDIR:-/tmp}/penne-app.XXXXXX")
trap 'rm -rf "$work"' EXIT

rm -rf "$app" "$out/Penne-$version.zip"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

# The binary: one build per architecture, joined. The terminal package uses
# cgo, so Intel builds through clang's x86_64 target.
for arch in arm64 amd64; do
	cc="clang -arch arm64"
	[ "$arch" = amd64 ] && cc="clang -arch x86_64"
	(cd "$root" && GOWORK=off CGO_ENABLED=1 GOOS=darwin GOARCH=$arch CC="$cc" \
		go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/penne-$arch" ./cmd/penne)
done
lipo -create -output "$app/Contents/MacOS/penne" "$work/penne-arm64" "$work/penne-amd64"

# The icon: the logo on Apple's icon grid (its rounded square 824 of 1024
# points, centred), at every size an .icns holds.
mkdir -p "$work/Penne.iconset"
for size in 16 32 128 256 512; do
	for scale in 1 2; do
		px=$((size * scale))
		name="icon_${size}x${size}"
		[ "$scale" = 2 ] && name="${name}@2x"
		# The logo's square spans 1090 of its 1254 units: draw the whole logo
		# at 824/1090 of the canvas so the square lands on the grid.
		inner=$((px * 824 * 1254 / 1090 / 1024))
		pad=$(((px - inner) / 2))
		rsvg-convert -w "$inner" -h "$inner" --page-width "$px" --page-height "$px" \
			--left "$pad" --top "$pad" "$root/assets/logo.svg" -o "$work/Penne.iconset/$name.png"
	done
done
iconutil -c icns -o "$app/Contents/Resources/Penne.icns" "$work/Penne.iconset"

cat >"$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>Penne</string>
	<key>CFBundleDisplayName</key><string>Penne</string>
	<key>CFBundleIdentifier</key><string>com.adrianlungu.penne</string>
	<key>CFBundleExecutable</key><string>penne</string>
	<key>CFBundleIconFile</key><string>Penne</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>$version</string>
	<key>CFBundleVersion</key><string>$version</string>
	<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	<key>LSMinimumSystemVersion</key><string>12.0</string>
	<key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>NSHumanReadableCopyright</key><string>MIT License</string>
</dict>
</plist>
PLIST
plutil -lint -s "$app/Contents/Info.plist"

# Joining the architectures dropped the linker's signature: sign the whole
# bundle again, ad hoc.
codesign --force --sign - --timestamp=none "$app"
codesign --verify --strict "$app"

(cd "$out" && ditto -c -k --sequesterRsrc --keepParent Penne.app "Penne-$version.zip")
echo "$out/Penne-$version.zip"
