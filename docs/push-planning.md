# Instant Notifications Without FCM: Plan

> Status: Planning
> Scope: a kept-open connection on Android (Signal's approach), the server's keepalive, and the catch-up that stays as the floor.

## 1. The problem

A share or a shared edit reaches a phone only through the WorkManager catch-up: every 15
minutes at best, hours once Android's standby buckets push a rarely opened app down
(2026-12-07: "Oh nooo" shared with Shaun at 10:29, nothing on the phone by 10:37; the same
for a note shared with Angelica). Opening the app before the catch-up runs then marks the
change seen, so the late notification never comes at all.

The server, feed and both describers are fine: a share produces "Shaun shared Groceries with
You (editor)" on the desk and in the app's code (checked with throwaway tests, since removed).
The gap is delivery. Android freezes a backgrounded app, and its stream with it.

## 2. Constraints

- **No FCM and no third-party push.** No Google, no ntfy or other UnifiedPush distributor:
  nothing for anyone to install besides chit.
- **Self-hosting stays zero-config.** Nothing new to set on the server.
- chitd on the desk keeps its stream and needs nothing new.

## 3. The approach: Signal without Play Services

Signal, when it can't use FCM, keeps its own WebSocket open in a foreground service of type
`remoteMessaging`, with a persistent "Background connection enabled" notification. It costs
more battery than FCM, and it is the only way to be instant on Android with no push service.
One reported bug to avoid: a half-open socket while the screen is off goes unnoticed, so it
never reconnects.

chit already has the connection: the SSE stream. The work is keeping it alive while the app
is out of sight, and noticing when it has silently died.

| Mode | Latency | Cost |
|---|---|---|
| Stay connected (new, default on Android) | seconds | a permanent silent notification, some battery |
| Every 15 minutes (today) | 15 min to hours | none |

The catch-up runs in both modes as the floor.

## 4. Server

Only the keepalive changes.

- `GET /api/chit/stream?ping=N` lets a client ask for a ping every 50 to 300 seconds
  (default stays 50). The phone's service asks for about 240, so the radio wakes four times
  an hour, not seventy.
- The proxy in front of chit (Traefik on Dokploy) must not drop an idle connection sooner
  than that. Check its idle timeout, and note it in the README for self-hosters behind other
  proxies.
- The ping is what lets the client spot a dead connection (5.3), so the server must keep
  sending it on time even when no changes flow. It already does.

## 5. App

### 5.1 The service

- A foreground service of type `remoteMessaging`, with permissions `FOREGROUND_SERVICE` and
  `FOREGROUND_SERVICE_REMOTE_MESSAGING` (normal permissions, granted at install). Not
  `dataSync`: Android 15 caps that at 6 hours a day and won't start it at boot.
- It runs a headless Dart entrypoint holding the stream: catch up from the replica's cursor,
  stream with `?ping=240`, and on each change run `notifyActivity`. It reuses `ChitApi.stream`,
  `catchUp` and the replica; the WAL already keeps it apart from the UI and the worker.
- The catch-up-and-notify work in `background.dart`'s `_run` moves into one function the
  worker and the service share.
- Its notification: a silent, minimum-importance entry, "Connected for shared notes", on its
  own channel so the person can collapse it without touching shared-edit notifications.
- Plugin choice to settle first: `flutter_foreground_task` (a TaskHandler in its own
  isolate) against a small Kotlin service that starts a `FlutterEngine` on a Dart
  entrypoint. Whichever can declare `remoteMessaging` and survives the app being swiped away.

### 5.2 When it runs

- Started when the person signs in or turns the setting on (user actions, which Android 14
  and later require for starting a foreground service), and again at boot and after an
  update.
- While the UI is in front, its own stream is live and the service's stream is a second
  connection. Accept that for now; the service could pause while the UI is resumed as a
  later refinement.
- Signed out: the service stops.

### 5.3 Staying honest about the connection

- **Read deadline** of twice the requested ping (480 s). No byte in that time means the
  connection is dead (Signal's half-open bug), so drop it and reconnect.
- **Reconnect on network change** (Wi-Fi to cellular and back), not only on error.
- **Backoff** as the UI's engine does: 1 s doubling to 15 s while the server is unreachable.

### 5.4 Settings

The account menu's notification setting becomes:

- **Stay connected** (default on Android): instant, with the battery note under it.
- **Every 15 minutes**: today's behavior.

"Shared edits" on or off stays as it is. With shared edits off the service stops too:
reminders are exact alarms and don't need it.

### 5.5 Floor

The WorkManager catch-up stays in both modes. It also restarts the service if Android
killed it.

## 6. Play Store

- The Play Console App content page needs a foreground service declaration for
  `remoteMessaging`: the feature, what deferring it would do, and a demo video. The story is
  close to Google's own description ("relaying text communication to another device"):
  shared notes are text another person writes. Rejection is possible. If it comes, the Play
  build ships with Every 15 minutes only, and the service lives in a sideloaded build.

## 7. Slices

1. **Server keepalive.** `?ping=` with bounds and a test; Traefik's idle timeout checked.
2. **The service.** The shared catch-up-and-notify function, the service and its Dart
   entrypoint, read deadline, network-change reconnect, boot and update restart, the
   settings choice. Tested on a real phone: the "Oh nooo" case with the app swiped away,
   notification within seconds; then overnight, with notifications still arriving in the
   morning and battery use recorded.
3. **Docs and release.** `docs/design.md`'s Notifications section, the README (proxy idle
   timeout), the Play declaration, a release to internal testing.

## 8. Open questions

- Is `remoteMessaging` startable from `BOOT_COMPLETED` on Android 15 and later? If not, the
  next catch-up or app launch starts it.
- Does a `remoteMessaging` service keep network access in Doze without the battery
  optimization exemption, or does Stay connected need to ask for that too?
- Traefik's idle timeout on the Dokploy box, against a 240-second ping.
- Battery: what an overnight run actually costs, and whether 240 s holds through carrier NAT
  (some drop idle mappings sooner; the read deadline catches it either way).

## Sources

- [Signal: notification reliability without Play Services](https://aboutsignal.com/news/signal-improves-notification-reliability-for-devices-without-google-play-services/)
- [Signal issue #14998: no reconnect after a half-open socket](https://github.com/signalapp/Signal-Android/issues/14998)
- [Android 15 behavior changes](https://developer.android.com/about/versions/15/behavior-changes-15) and [foreground service timeouts](https://developer.android.com/develop/background-work/services/fgs/timeout)
- [Foreground service types](https://developer.android.google.cn/develop/background-work/services/fgs/service-types)
- [Play Console: foreground service requirements](https://support.google.com/googleplay/android-developer/answer/13392821?hl=en)
