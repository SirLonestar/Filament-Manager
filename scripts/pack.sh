#!/usr/bin/env bash
# Baut FilamentManager-Windows.zip im angegebenen Ordner (sonst dist).
set -euo pipefail
out=$(mkdir -p "${1:-dist}" && cd "${1:-dist}" && pwd)
cd "$(dirname "$0")/.."
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o "$dir/FilamentManager.exe" .

# In der ZIP heißen die Dateien anders als im Repository.
links='1s/README/Anleitung/; s#web/licenses\.txt#Lizenzen.txt#g'
sed "$links" README.md > "$dir/Anleitung.md"
sed "$links" README.en.md > "$dir/Anleitung.en.md"
cp LICENSE.md "$dir/"
cp web/licenses.txt "$dir/Lizenzen.txt"
mkdir "$dir/Station"
cp station/*.md "$dir/Station/"
for board in esp32 esp32s3; do
  gzip -dc "station/firmware/$board.bin.gz" > "$dir/Station/firmware-$board.bin"
done

rm -f "$out/FilamentManager-Windows.zip"
(cd "$dir" && zip -qr -X "$out/FilamentManager-Windows.zip" .)
