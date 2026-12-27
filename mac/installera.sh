#!/bin/bash
# Installerar Kodbox-ikonen, som visar filarkivet som en disk i Finder.
#
#   mac/installera.sh [server] [port]
#
# Appen byggs på din egen dator och läggs i ~/Applications. Skriptet går
# att köra igen, till exempel för att byta server eller nyckel.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
dir=${KODBOX_APP_DIR:-$HOME/Library/Application Support/Kodbox}
apps=${KODBOX_APPS:-$HOME/Applications}
host=${1:-}
port=${2:-22}
fail() { echo "$*" >&2; exit 1; }

[ "$(uname)" = Darwin ] || fail "Det här är för macOS."
command -v swiftc >/dev/null || fail "Apples utvecklarverktyg saknas. Kör: xcode-select --install"
if ! [ -x /opt/homebrew/bin/rclone ] && ! [ -x /usr/local/bin/rclone ]; then
  command -v brew >/dev/null || fail "rclone saknas. Installera Homebrew (https://brew.sh) och kör sedan: brew install rclone"
  read -r -p "rclone saknas. Installera det med Homebrew? [j/N] " answer
  [ "$answer" = j ] || fail "Avbrutet."
  brew install rclone
fi

[ -n "$host" ] || read -r -p "Kodbox adress (den du ringer upp med ssh): " host
[ -n "$host" ] || fail "Ingen adress."
key=${KODBOX_KEY:-}
[ -n "$key" ] || read -r -p "SSH-nyckel [$HOME/.ssh/id_ed25519]: " key
key=${key:-$HOME/.ssh/id_ed25519}
key=${key/#\~/$HOME}
[ -f "$key" ] || fail "Nyckeln $key finns inte."

mkdir -p "$dir" "$apps"
chmod 700 "$dir"

# Serverns nyckel tas från din egen known_hosts, så att appen bara
# ansluter till den server du redan har ringt upp.
name=$host
[ "$port" = 22 ] || name="[$host]:$port"
ssh-keygen -F "$name" -f "${KODBOX_KNOWN_HOSTS:-$HOME/.ssh/known_hosts}" 2>/dev/null | grep -v '^#' > "$dir/known_hosts" ||
  fail "Datorn känner inte igen $name än. Ring upp Kodbox en gång med ssh och kör sedan skriptet igen."

agent=false
if ! ssh-keygen -y -P '' -f "$key" >/dev/null 2>&1; then
  agent=true
  echo "Nyckeln har en lösenfras. Lägg den i nyckelringen: ssh-add --apple-use-keychain $key"
fi
cat > "$dir/rclone.conf" <<CONF
[kodbox]
type = sftp
host = $host
port = $port
user = kodbox
key_file = $key
key_use_agent = $agent
known_hosts_file = $dir/known_hosts
shell_type = none
connections = 2
CONF
chmod 600 "$dir/rclone.conf"

echo "Bygger appen ..."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
app=$tmp/Kodbox.app
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$tmp/ikon.iconset"
swiftc -O -o "$app/Contents/MacOS/Kodbox" "$here/Kodbox.swift"
swiftc -o "$tmp/ikon" "$here/ikon.swift"
"$tmp/ikon" "$tmp/ikon.png"
for s in 16 32 128 256 512; do
  sips -z $s $s "$tmp/ikon.png" --out "$tmp/ikon.iconset/icon_${s}x$s.png" >/dev/null
  sips -z $((s * 2)) $((s * 2)) "$tmp/ikon.png" --out "$tmp/ikon.iconset/icon_${s}x$s@2x.png" >/dev/null
done
iconutil -c icns "$tmp/ikon.iconset" -o "$app/Contents/Resources/Kodbox.icns"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>Kodbox</string>
<key>CFBundleIdentifier</key><string>se.kodbox.arkiv</string>
<key>CFBundleExecutable</key><string>Kodbox</string>
<key>CFBundleIconFile</key><string>Kodbox</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>1.0</string>
<key>CFBundleDevelopmentRegion</key><string>sv</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
codesign --force --sign - "$app" 2>/dev/null
# Bara en app som är vår byts ut.
if [ -e "$apps/Kodbox.app" ]; then
  grep -q se.kodbox.arkiv "$apps/Kodbox.app/Contents/Info.plist" || fail "$apps/Kodbox.app är något annat. Flytta den först."
  pgrep -qf "$apps/Kodbox.app/Contents/MacOS/Kodbox" && fail "Kodbox är igång. Koppla från och avsluta appen först."
  rm -rf "$apps/Kodbox.app"
fi
mv "$app" "$apps/Kodbox.app"
echo "Klart. Appen ligger i $apps/Kodbox.app. Dra den till Dock om du vill."
