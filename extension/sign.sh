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
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
env_file=${AMO_ENV:-$HOME/.config/amo.env}
[ -r "$env_file" ] || { echo "no AMO credentials at $env_file" >&2; exit 1; }
set -a
# shellcheck disable=SC1090
. "$env_file"
set +a

bunx web-ext lint --source-dir "$here/firefox"
bunx web-ext sign --channel unlisted --source-dir "$here/firefox" \
	--artifacts-dir "$here/web-ext-artifacts" --ignore-files '../test/**'
ls -t "$here"/web-ext-artifacts/*.xpi | head -1
