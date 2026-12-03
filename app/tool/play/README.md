# play

Releases the Android app through the Google Play Developer API, so a test
build needs no trip to Play Console. `app/tool/play-release.sh` builds the
bundle and sends it to internal testing in one step; `go run . help` lists
the rest (promote, tracks, next-code).

## Setup, once

The API only takes a Google Cloud service account.

1. In the Google Cloud console, pick or create a project, enable the
   **Google Play Android Developer API**, and create a service account (no
   project roles needed). Under its **Keys**, add a JSON key.
2. In Play Console, **Users and permissions**, invite the service account's
   email. Under app permissions, add chit with **Release to testing tracks**
   (and **Release to production** if `promote -to production` should work).
3. Save the key as `~/.config/play-chit.json`, mode 600, and keep a copy in
   1Password: whoever holds it can release chit.
4. Check it: `go run . tracks` lists each track's releases.

An app that has never been published only takes draft releases: upload
with `-status draft` and roll the first one out in Play Console.
