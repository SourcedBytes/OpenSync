#!/bin/sh
# Builds the openroute desktop app for release into desktop/release/.
#
#   ./build.sh [darwin|windows|linux|all]   (default: all)
#
# darwin needs macOS (cgo, lipo, codesign). windows cross-compiles without cgo
# from any OS. linux builds in Docker (golang:bookworm with GTK 3 and
# WebKitGTK 4.1, through Wails' gtk3 build tag), for amd64 and arm64.
# darwin adds private_mac_apis so the webview can be transparent over the
# window's vibrancy; that build is not for the Mac App Store.
#
# The macOS app and the Linux archives contain the licence and third-party
# notices. The single-file programs can't, so attach the copies this script
# leaves in desktop/release/ to every release as well.
set -eu

cd "$(dirname "$0")"
DESKTOP=$(pwd)
OUT="$DESKTOP/release"
VERSION=$(sed -n 's/^const Version = "\(.*\)"/\1/p' ../internal/cli/cli.go)
GO_IMAGE=${GO_IMAGE:-golang:1.27-bookworm}
FLAGS="-trimpath -buildvcs=false -tags production"
TARGETS=${1:-all}

log() { printf '== %s\n' "$*"; }
copy_notices() { cp ../LICENSE ../THIRD_PARTY_NOTICES.txt "$1/"; }

frontend() {
	log "frontend"
	(cd frontend && npm ci --no-audit --no-fund >/dev/null && npm run build >/dev/null)
}

darwin() {
	log "darwin universal $VERSION"
	tmp=$(mktemp -d)
	for arch in arm64 amd64; do
		CGO_ENABLED=1 GOOS=darwin GOARCH=$arch \
			CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 MACOSX_DEPLOYMENT_TARGET=12.0 \
			go build $FLAGS,private_mac_apis -ldflags="-w -s" -o "$tmp/openroute-$arch" .
	done
	app="$tmp/openroute.app"
	mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
	lipo -create -output "$app/Contents/MacOS/openroute" "$tmp/openroute-arm64" "$tmp/openroute-amd64"
	cp build/darwin/Info.plist "$app/Contents/Info.plist"
	cp build/darwin/icons.icns "$app/Contents/Resources/icons.icns"
	copy_notices "$app/Contents/Resources"
	codesign --force --deep --sign - "$app"
	codesign --verify --deep --strict "$app"
	rm -f "$OUT/openroute-desktop-darwin-universal.zip"
	# The updater uses plain unzip, so metadata sidecars can break the signature.
	(cd "$tmp" && ditto -c -k --norsrc --noextattr --noqtn --keepParent openroute.app openroute.zip)
	mkdir "$tmp/unpacked"
	unzip -q "$tmp/openroute.zip" -d "$tmp/unpacked"
	metadata=$(cd "$tmp/unpacked" && find . \( -name '._*' -o -name '__MACOSX' \) -print)
	if [ -n "$metadata" ]; then
		printf 'Error: macOS ZIP contains metadata entries: %s\n' "$(printf '%s' "$metadata" | tr '\n' ' ')" >&2
		exit 1
	fi
	codesign --verify --deep --strict "$tmp/unpacked/openroute.app"
	mv "$tmp/openroute.zip" "$OUT/openroute-desktop-darwin-universal.zip"
	rm -rf "$tmp"
}

windows() {
	for arch in amd64 arm64; do
		log "windows $arch $VERSION"
		wails3 generate syso -arch $arch -icon build/windows/icon.ico -manifest build/windows/wails.exe.manifest \
			-info build/windows/info.json -out "wails_windows_$arch.syso" >/dev/null
		CGO_ENABLED=0 GOOS=windows GOARCH=$arch go build $FLAGS -ldflags="-w -s -H windowsgui" \
			-o "$OUT/openroute-desktop-windows-$arch.exe" . || { rm -f "wails_windows_$arch.syso"; exit 1; }
		rm -f "wails_windows_$arch.syso"
	done
}

linux() {
	root=$(cd .. && pwd)
	for arch in amd64 arm64; do
		log "linux $arch $VERSION (Docker)"
		docker run --rm --platform "linux/$arch" -v "$root:/src" -v "$(go env GOMODCACHE):/gomod" -w /src/desktop \
			-e HOME=/tmp -e GOFLAGS=-buildvcs=false -e GOCACHE=/tmp/gocache -e GOMODCACHE=/gomod "$GO_IMAGE" sh -ec "
				apt-get update -qq >/dev/null
				DEBIAN_FRONTEND=noninteractive apt-get install -y -qq libgtk-3-dev libwebkit2gtk-4.1-dev >/dev/null
				go build $FLAGS,gtk3 -ldflags='-w -s' -o /tmp/openroute .
				chown $(id -u):$(id -g) /tmp/openroute
				cp /tmp/openroute release/.linux-$arch"
		pkg=$(mktemp -d)/openroute-desktop
		mkdir -p "$pkg"
		mv "$OUT/.linux-$arch" "$pkg/openroute-desktop"
		if command -v sips >/dev/null; then sips -z 512 512 build/appicon.png --out "$pkg/openroute.png" >/dev/null; else cp build/appicon.png "$pkg/openroute.png"; fi
		copy_notices "$pkg"
		sed 's#^Exec=.*#Exec=openroute-desktop#' build/linux/desktop >"$pkg/openroute.desktop"
		cat >"$pkg/install.sh" <<'EOF'
#!/bin/sh
# Installs the openroute desktop app for this user: ~/.local/bin/openroute-desktop,
# a menu entry and an icon. It does not touch an openroute CLI you have installed.
set -eu
cd "$(dirname "$0")"
mkdir -p "$HOME/.local/bin" "$HOME/.local/share/applications" "$HOME/.local/share/icons/hicolor/512x512/apps"
install -m 755 openroute-desktop "$HOME/.local/bin/openroute-desktop"
sed "s#^Exec=.*#Exec=$HOME/.local/bin/openroute-desktop#" openroute.desktop >"$HOME/.local/share/applications/openroute.desktop"
cp openroute.png "$HOME/.local/share/icons/hicolor/512x512/apps/openroute.png"
echo "Installed $HOME/.local/bin/openroute-desktop; find openroute in your app menu."
EOF
		chmod +x "$pkg/install.sh"
		tar -C "$(dirname "$pkg")" -czf "$OUT/openroute-desktop-linux-$arch.tar.gz" openroute-desktop
		rm -rf "$(dirname "$pkg")"
	done
}

mkdir -p "$OUT"
copy_notices "$OUT"
frontend
case $TARGETS in
darwin) darwin ;;
windows) windows ;;
linux) linux ;;
all) darwin; windows; linux ;;
*) echo "usage: $0 [darwin|windows|linux|all]" >&2; exit 2 ;;
esac
log "done: $OUT"
ls -l "$OUT"
