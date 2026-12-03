#!/usr/bin/env bash
# Builds the Android bundle and releases it on a Google Play track:
# internal testing unless told otherwise.
#
#   app/tool/play-release.sh                   # internal testing
#   app/tool/play-release.sh beta "Fixes the share sheet"
#
# The version code is the next one Play will take (or pubspec's, if that is
# higher), so test builds never need a pubspec bump; the version name stays
# pubspec's. Setup: app/tool/play/README.md.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
app=$(dirname "$here")
track=${1:-internal}
notes=${2:-}

play() { (cd "$here/play" && go run . "$@"); }

next=$(play next-code)
pubspec=$(sed -n 's/^version: .*+\([0-9]*\)$/\1/p' "$app/pubspec.yaml")
code=$(( next > pubspec ? next : pubspec ))
echo "Building version code $code..."
(cd "$app" && flutter build appbundle --release --build-number="$code")
play upload -track "$track" -notes "$notes" "$app/build/app/outputs/bundle/release/app-release.aab"
