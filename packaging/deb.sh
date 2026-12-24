#!/bin/sh
# Packs bin/crossplay-server into bin/crossplay-server_amd64.deb. Usage: packaging/deb.sh 1.0.0
set -eu
cd "$(dirname "$0")/.."
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
chmod 755 "$root"
install -Dm755 bin/crossplay-server "$root/usr/bin/crossplay-server"
install -Dm644 packaging/crossplay-server.desktop "$root/usr/share/applications/crossplay-server.desktop"
install -Dm644 packaging/icon.png "$root/usr/share/icons/hicolor/256x256/apps/crossplay-server.png"
install -Dm644 LICENSE "$root/usr/share/doc/crossplay-server/copyright"
mkdir "$root/DEBIAN"
cat > "$root/DEBIAN/control" <<CONTROL
Package: crossplay-server
Version: $1
Architecture: amd64
Maintainer: gwennocas <189466488+gwennocas@users.noreply.github.com>
Depends: libgtk-3-0, libwebkit2gtk-4.1-0, tar
Recommends: curl, pkexec | policykit-1
Section: games
Priority: optional
Homepage: https://github.com/gwennocas/crossplay-server
Description: Minecraft server for Java, Bedrock and mobile players
 Desktop app that sets up and runs Paper with Geyser and Floodgate.
CONTROL
dpkg-deb --build --root-owner-group "$root" bin/crossplay-server_amd64.deb
