#!/usr/bin/env bash
# Signs the Firefox extension as unlisted (private: it never appears on
# addons.mozilla.org) and leaves the .xpi in extension/web-ext-artifacts.
# Open that file in Firefox to install it.
#
#   extension/sign.sh
#
# AMO's API credentials come from ~/.config/amo.env (mode 600), which holds
# WEB_EXT_API_KEY (the JWT issuer) and WEB_EXT_API_SECRET; the 1Password
# item "AMO API key (chit extension signing)" is their backup. Each upload
# needs a new version: bump "version" in firefox/manifest.json first.
#
# Signing usually takes a minute or two, but AMO can hold a version for a
# person to look at. This waits up to an hour, asking every minute.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
env_file=${AMO_ENV:-$HOME/.config/amo.env}
[ -r "$env_file" ] || { echo "no AMO credentials at $env_file" >&2; exit 1; }
set -a
# shellcheck disable=SC1090
. "$env_file"
set +a

webext="web-ext@10.9.0"
id=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["browser_specific_settings"]["gecko"]["id"])' "$here/firefox/manifest.json")
version=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' "$here/firefox/manifest.json")
out="$here/web-ext-artifacts"
mkdir -p "$out"

bunx "$webext" lint --source-dir "$here/firefox"
# upload, and wait a couple of minutes for the usual quick signing
log=$(mktemp)
trap 'rm -f "$log"' EXIT
set +e
bunx "$webext" sign --channel unlisted --source-dir "$here/firefox" --artifacts-dir "$out" \
	--ignore-files '../test/**' --approval-timeout 180000 2>&1 | tee "$log"
set -e
xpi=$(ls -t "$out"/*.xpi 2>/dev/null | head -1 || true)
if [ -n "$xpi" ] && grep -q "$version" <<<"$xpi"; then
	echo "$xpi"
	exit 0
fi

# still in AMO's queue: ask about that version until it's signed
vid=$(grep -o 'versions/[0-9]*' "$log" | head -1 | cut -d/ -f2)
[ -n "$vid" ] || { echo "the upload failed; see above" >&2; exit 1; }
echo "AMO is still reviewing version $version (id $vid); asking every minute for up to an hour."
for _ in $(seq 1 60); do
	status=$(python3 -I "$here/amo.py" status "$id" "$vid")
	case "$status" in
	*'"is_signed": true'*)
		python3 -I "$here/amo.py" fetch "$id" "$vid" "$out/chit-$version.xpi"
		echo "$out/chit-$version.xpi"
		exit 0
		;;
	*'"file_status": "disabled"'*)
		echo "AMO turned version $version down: $status" >&2
		exit 1
		;;
	esac
	sleep 60
done
echo "not signed after an hour; run again later with: extension/amo.py fetch $id $vid $out/chit-$version.xpi" >&2
exit 1
