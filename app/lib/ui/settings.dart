import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../notifications.dart';
import '../state/providers.dart';
import 'expressive.dart';
import 'feedback.dart';
import 'haptics.dart';
import 'layout.dart';
import 'labels_ui.dart';
import 'password_ui.dart';
import 'people.dart';
import 'theme.dart';

/// Whether this phone tells of other people's edits to shared notes.
final _notifyActivityProvider = FutureProvider<bool>((ref) => activityEnabled(ref.watch(replicaProvider)));

const _power = MethodChannel('chit/power');

/// Whether Android leaves the background catch-up alone (no battery
/// optimization); null where it doesn't apply.
final _exemptProvider = FutureProvider.autoDispose<bool?>((ref) async {
  try {
    return await _power.invokeMethod<bool>('exempt');
  } on MissingPluginException {
    return null;
  }
});

/// Whether reminders can come on the minute; null where it does not apply.
/// Read afresh each time Settings opens (it is granted in Android's own
/// settings, away from here).
final _exactProvider = FutureProvider.autoDispose<bool?>((ref) => exactRemindersAllowed());

/// Settings: the account, labels, and on a phone its notifications. A
/// dialog on expanded windows, a full-screen one on compact ones.
Future<void> showSettings(BuildContext context) {
  return showAdaptive<void>(
    context,
    compact: CompactForm.fullscreen,
    build: (_, inDialog) => _Settings(fullscreen: !inDialog),
  );
}

class _Settings extends ConsumerStatefulWidget {
  const _Settings({required this.fullscreen});
  final bool fullscreen;

  @override
  ConsumerState<_Settings> createState() => _SettingsState();
}

class _SettingsState extends ConsumerState<_Settings> {
  late final AppLifecycleListener _lifecycle;

  @override
  void initState() {
    super.initState();
    // Refresh Android system permission states when returning from Settings.
    _lifecycle = AppLifecycleListener(
      onResume: () {
        ref.invalidate(_exactProvider);
        ref.invalidate(_exemptProvider);
      },
    );
  }

  @override
  void dispose() {
    _lifecycle.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final fullscreen = widget.fullscreen;
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final session = ref.watch(sessionProvider).value;
    final suggestions = ref.watch(suggestionsProvider).value ?? SuggestionsState.unavailable;
    final name = session?.user.display ?? '';
    final email = session?.user.email.trim() ?? '';
    final host = session == null ? '' : Uri.parse(session.server).host;
    final subtitleLines = [if (email.isNotEmpty) email, if (host.isNotEmpty) host];

    Widget heading(String text) => Padding(
      padding: const EdgeInsets.fromLTRB(32, 20, 32, 8),
      child: Text(text, style: theme.textTheme.titleSmall?.copyWith(color: scheme.primary)),
    );

    final list = ListView(
      shrinkWrap: !fullscreen,
      padding: const EdgeInsets.only(bottom: 24),
      children: [
        heading('Account'),
        SegmentedList(
          children: [
            ListTile(
              leading: session == null ? null : PersonAvatar(id: session.user.id, radius: 20, name: name),
              title: Text(name, maxLines: 1, overflow: TextOverflow.ellipsis),
              // the account, and the server it is on
              subtitle: subtitleLines.isEmpty
                  ? null
                  : Text(subtitleLines.join('\n'), maxLines: 2, overflow: TextOverflow.ellipsis),
              isThreeLine: subtitleLines.length > 1,
            ),
            ListTile(
              leading: const Icon(Icons.password),
              title: const Text('Change password'),
              trailing: const Icon(Icons.chevron_right),
              onTap: () => showChangePassword(context),
            ),
            ListTile(
              leading: const Icon(Icons.logout),
              title: const Text('Sign out'),
              onTap: () {
                Navigator.pop(context);
                unawaited(ref.read(sessionProvider.notifier).signOut());
              },
            ),
          ],
        ),
        heading('Notes'),
        SegmentedList(
          children: [
            ListTile(
              leading: const Icon(Icons.label_outline),
              title: const Text('Labels'),
              subtitle: const Text('Create, rename and delete'),
              trailing: const Icon(Icons.chevron_right),
              onTap: () => showEditLabels(context),
            ),
            if (suggestions.available)
              SwitchListTile(
                secondary: const Icon(Icons.new_label_outlined),
                title: const Text('Label suggestions'),
                subtitle: const Text('Suggest a label for new notes'),
                value: suggestions.enabled,
                onChanged: (v) async {
                  tick();
                  try {
                    await ref.read(engineProvider)?.setSuggestionsEnabled(v);
                  } on Object {
                    showMessage("Couldn't save that setting right now");
                  }
                },
              ),
          ],
        ),
        if (notificationsSupported) ...[
          heading('Notifications'),
          SegmentedList(
            children: [
              SwitchListTile(
                secondary: const Icon(Icons.group_outlined),
                title: const Text('Shared edits'),
                subtitle: const Text('When someone changes a note shared with you'),
                value: ref.watch(_notifyActivityProvider).value ?? true,
                onChanged: (v) async {
                  tick();
                  await setActivityEnabled(ref.read(replicaProvider), v);
                  ref.invalidate(_notifyActivityProvider);
                  if (v) await askNotificationPermission();
                },
              ),
              // without it, Android may hold a reminder back a few minutes
              if (ref.watch(_exactProvider).value case final exact?)
                ListTile(
                  leading: const Icon(Icons.alarm_outlined),
                  title: const Text('Reminders on time'),
                  subtitle: Text(
                    exact ? 'Reminders come on the minute' : 'Without this, a reminder can come a few minutes late',
                  ),
                  trailing: exact
                      ? Icon(Icons.check_circle, color: scheme.primary)
                      : FilledButton.tonal(onPressed: askExactReminders, child: const Text('Allow')),
                ),
              // battery optimization otherwise stretches the 15-minute
              // catch-up to hours
              if (ref.watch(_exemptProvider).value case final exempt?)
                ListTile(
                  leading: const Icon(Icons.sync_outlined),
                  title: const Text('Background sync'),
                  subtitle: Text(
                    exempt
                        ? 'chit checks for changes while it is closed'
                        : 'In Battery, set chit to Unrestricted so it can check while closed',
                  ),
                  trailing: exempt
                      ? Icon(Icons.check_circle, color: scheme.primary)
                      : FilledButton.tonal(
                          onPressed: () => _power.invokeMethod<void>('ask'),
                          child: const Text('Open'),
                        ),
                ),
            ],
          ),
        ],
      ],
    );

    if (fullscreen) {
      return Scaffold(
        backgroundColor: scheme.surfaceContainer,
        appBar: AppBar(
          backgroundColor: WidgetStateColor.resolveWith(
            (s) => s.contains(WidgetState.scrolledUnder) ? scheme.surfaceContainerHigh : scheme.surfaceContainer,
          ),
          leading: IconButton(tooltip: 'Close', icon: const Icon(Icons.close), onPressed: () => Navigator.pop(context)),
          title: const Text('Settings'),
        ),
        body: list,
      );
    }
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 24, 24, 0),
          child: Text('Settings', style: theme.textTheme.headlineSmallEmphasized),
        ),
        Flexible(child: list),
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 0, 24, 24),
          child: Align(
            alignment: Alignment.centerRight,
            child: TextButton(onPressed: () => Navigator.pop(context), child: const Text('Done')),
          ),
        ),
      ],
    );
  }
}
