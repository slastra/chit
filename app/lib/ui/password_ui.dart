import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../state/providers.dart';
import 'auth_layout.dart';
import 'expressive.dart';
import 'feedback.dart';
import 'layout.dart';
import 'theme.dart';

/// Changes the signed-in account's password: the current one, then the
/// new. Other devices are signed out; this one stays in.
Future<void> showChangePassword(BuildContext context) =>
    showAdaptive<void>(context, build: (_, inDialog) => _ChangePassword(inDialog: inDialog));

class _ChangePassword extends ConsumerStatefulWidget {
  const _ChangePassword({required this.inDialog});
  final bool inDialog;

  @override
  ConsumerState<_ChangePassword> createState() => _ChangePasswordState();
}

class _ChangePasswordState extends ConsumerState<_ChangePassword> {
  final _current = TextEditingController();
  final _next = TextEditingController();
  bool _show = false;
  bool _busy = false;
  String? _currentError;
  String? _nextError;

  @override
  void dispose() {
    _current.dispose();
    _next.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    setState(() {
      _currentError = _current.text.isEmpty ? 'Enter your current password' : null;
      _nextError = _next.text.length < 8
          ? 'Use at least 8 characters'
          : _next.text == _current.text
          ? 'Choose a password you aren’t using now'
          : null;
    });
    if (_currentError != null || _nextError != null) return;
    setState(() => _busy = true);
    try {
      await ref.read(sessionProvider.notifier).changePassword(_current.text, _next.text);
      TextInput.finishAutofillContext(); // offer to save the new password
      if (!mounted) return;
      Navigator.of(context).pop();
      showMessage('Password changed. Your other devices will ask for it.');
    } on ApiError catch (e) {
      setState(() => _currentError = e.message);
    } catch (_) {
      setState(() => _nextError = "Can't reach the server. Try again in a moment.");
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final email = ref.watch(sessionProvider).value?.user.email ?? '';
    final eye = IconButton(
      tooltip: _show ? 'Hide passwords' : 'Show passwords',
      icon: Icon(_show ? Icons.visibility_off_outlined : Icons.visibility_outlined),
      onPressed: () => setState(() => _show = !_show),
    );
    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 16, 24, 16),
      child: AutofillGroup(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Change password', style: theme.textTheme.headlineSmallEmphasized),
            const SizedBox(height: 8),
            Text(
              'Your other devices will sign out and ask for the new one. This one stays signed in.',
              style: theme.textTheme.bodyMedium?.copyWith(color: scheme.onSurfaceVariant),
            ),
            const SizedBox(height: 24),
            // for the password manager: which account this is
            Offstage(
              child: TextFormField(initialValue: email, autofillHints: const [AutofillHints.username]),
            ),
            TextField(
              controller: _current,
              autofocus: true,
              enabled: !_busy,
              obscureText: !_show,
              autofillHints: const [AutofillHints.password],
              textInputAction: TextInputAction.next,
              decoration: authField(context, 'Current password', Icons.lock_outline, error: _currentError),
            ),
            const SizedBox(height: 16),
            TextField(
              controller: _next,
              enabled: !_busy,
              obscureText: !_show,
              autofillHints: const [AutofillHints.newPassword],
              decoration: authField(
                context,
                'New password',
                Icons.key_outlined,
                error: _nextError,
                helper: 'At least 8 characters',
                suffix: eye,
              ),
              onSubmitted: (_) => unawaited(_save()),
            ),
            const SizedBox(height: 24),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              spacing: 8,
              children: [
                TextButton(onPressed: () => Navigator.of(context).pop(), child: const Text('Cancel')),
                adaptiveAction(
                  inDialog: widget.inDialog,
                  onPressed: _busy ? null : () => unawaited(_save()),
                  child: _busy ? const LoadingIndicator(size: 24) : const Text('Change password'),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
