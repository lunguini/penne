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
tags=$("$root/scripts/grammars.sh") # no copyleft grammars in a release
for arch in arm64 amd64; do
	cc="clang -arch arm64"
	[ "$arch" = amd64 ] && cc="clang -arch x86_64"
	(cd "$root" && GOWORK=off CGO_ENABLED=1 GOOS=darwin GOARCH=$arch CC="$cc" \
		go build -trimpath -tags "$tags" -ldflags "-s -w -X main.version=$version" -o "$work/penne-$arch" ./cmd/penne)
done
lipo -create -output "$app/Contents/MacOS/penne" "$work/penne-arm64" "$work/penne-amd64"

# The licences of the syntax grammars in the binary.
cp "$("$root/scripts/grammars.sh" notices)" "$app/Contents/Resources/THIRD_PARTY_NOTICES"
chmod 644 "$app/Contents/Resources/THIRD_PARTY_NOTICES"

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
	<!-- Open With and dropping on the Dock icon: text and source files and
	     folders, ranked Alternate so Penne never takes a default handler. -->
	<key>CFBundleDocumentTypes</key>
	<array>
		<dict>
			<key>CFBundleTypeName</key><string>Text and source code</string>
			<key>CFBundleTypeRole</key><string>Editor</string>
			<key>LSHandlerRank</key><string>Alternate</string>
			<key>LSItemContentTypes</key>
			<array>
				<string>net.daringfireball.markdown</string>
				<string>org.golang.go-source</string>
				<string>org.toml.toml</string>
				<string>public.plain-text</string>
				<string>public.source-code</string>
				<string>public.script</string>
				<string>public.shell-script</string>
				<string>public.json</string>
				<string>public.yaml</string>
				<string>public.xml</string>
			</array>
		</dict>
		<dict>
			<key>CFBundleTypeName</key><string>Folder</string>
			<key>CFBundleTypeRole</key><string>Viewer</string>
			<key>LSHandlerRank</key><string>Alternate</string>
			<key>LSItemContentTypes</key>
			<array><string>public.folder</string></array>
		</dict>
	</array>
	<!-- Types macOS may not declare: used only when nothing else does. -->
	<key>UTImportedTypeDeclarations</key>
	<array>
		<dict>
			<key>UTTypeIdentifier</key><string>net.daringfireball.markdown</string>
			<key>UTTypeDescription</key><string>Markdown document</string>
			<key>UTTypeConformsTo</key><array><string>public.plain-text</string></array>
			<key>UTTypeReferenceURL</key><string>https://daringfireball.net/projects/markdown/</string>
			<key>UTTypeTagSpecification</key>
			<dict>
				<key>public.filename-extension</key>
				<array><string>md</string><string>markdown</string><string>mdown</string><string>mkd</string></array>
				<key>public.mime-type</key><array><string>text/markdown</string></array>
			</dict>
		</dict>
		<dict>
			<key>UTTypeIdentifier</key><string>org.golang.go-source</string>
			<key>UTTypeDescription</key><string>Go source</string>
			<key>UTTypeConformsTo</key><array><string>public.source-code</string></array>
			<key>UTTypeTagSpecification</key>
			<dict>
				<key>public.filename-extension</key><array><string>go</string></array>
			</dict>
		</dict>
		<dict>
			<key>UTTypeIdentifier</key><string>org.toml.toml</string>
			<key>UTTypeDescription</key><string>TOML document</string>
			<key>UTTypeConformsTo</key><array><string>public.plain-text</string></array>
			<key>UTTypeTagSpecification</key>
			<dict>
				<key>public.filename-extension</key><array><string>toml</string></array>
				<key>public.mime-type</key><array><string>application/toml</string></array>
			</dict>
		</dict>
	</array>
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
