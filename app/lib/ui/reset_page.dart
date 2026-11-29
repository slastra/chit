import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../state/providers.dart';
import 'auth_layout.dart';
import 'expressive.dart';

/// Where a reset email's link lands (/reset/:token): a new password, then
/// signed in with it. The token says whose account and until when, so a
/// stale link says so before anyone types.
class ResetPage extends ConsumerStatefulWidget {
  const ResetPage({super.key, required this.token});
  final String token;

  @override
  ConsumerState<ResetPage> createState() => _ResetPageState();
}

/// The account and expiry a reset token carries (a JWT's claims), or null
/// when it isn't one.
({String email, DateTime expires})? resetClaims(String token) {
  final parts = token.split('.');
  if (parts.length != 3) return null;
  try {
    final claims = jsonDecode(utf8.decode(base64Url.decode(base64Url.normalize(parts[1])))) as Map;
    final email = claims['email'];
    final exp = claims['exp'];
    if (email is! String || exp is! num) return null;
    return (email: email, expires: DateTime.fromMillisecondsSinceEpoch(exp.toInt() * 1000));
  } catch (_) {
    return null;
  }
}

class _ResetPageState extends ConsumerState<ResetPage> {
  // the link's own server on the web; the household's elsewhere
  final _server = kIsWeb ? Uri.base.origin : 'https://chit.lastra.us';
  final _password = TextEditingController();
  late final _claims = resetClaims(widget.token);
  late bool _gone = _claims == null || _claims.expires.isBefore(DateTime.now());
  bool _busy = false;
  bool _show = false;
  String? _error;

  @override
  void dispose() {
    _password.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    if (_password.text.length < 8) {
      setState(() => _error = 'Use at least 8 characters');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    final api = ChitApi(server: _server);
    try {
      await api.confirmPasswordReset(widget.token, _password.text);
    } on ApiError catch (e) {
      // a spent or expired token is a 400 about the token; anything else
      // (a password the server refuses) belongs under the field
      setState(() => e.status == 400 && e.message.toLowerCase().contains('token') ? _gone = true : _error = e.message);
      return;
    } catch (_) {
      setState(() => _error = "Can't reach the server. Try again in a moment.");
      return;
    } finally {
      api.close();
      if (mounted) setState(() => _busy = false);
    }
    TextInput.finishAutofillContext(); // offer to save the new password
    try {
      await ref.read(sessionProvider.notifier).signIn(_server, _claims!.email, _password.text);
      if (mounted) context.go('/');
    } catch (_) {
      if (mounted) context.go('/login');
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    Widget lead(String text) => Text(text, style: theme.textTheme.bodyLarge?.copyWith(color: scheme.onSurfaceVariant));
    final big = authButton(context);
    final me = ref.watch(sessionProvider).value;

    final List<Widget> children;
    if (_gone) {
      children = [
        Text('This link has expired', style: theme.textTheme.headlineMedium),
        const SizedBox(height: 8),
        lead('Reset links work once, for a short while. Ask for a new one from the sign-in page.'),
        const SizedBox(height: 32),
        FilledButton.tonal(
          style: big,
          onPressed: () => context.go(me == null ? '/login' : '/'),
          child: Text(me == null ? 'Back to sign in' : 'Go to my notes'),
        ),
      ];
    } else {
      children = [
        Text('Choose a new password', style: theme.textTheme.headlineMedium),
        const SizedBox(height: 8),
        lead('For ${_claims!.email}. Other devices signed in to this account will need the new one.'),
        const SizedBox(height: 28),
        AutofillGroup(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // for the password manager: which account this password is for
              Offstage(
                child: TextFormField(initialValue: _claims.email, autofillHints: const [AutofillHints.username]),
              ),
              TextField(
                controller: _password,
                autofocus: true,
                decoration: authField(
                  context,
                  'New password',
                  Icons.key_outlined,
                  error: _error,
                  helper: 'At least 8 characters',
                  suffix: IconButton(
                    tooltip: _show ? 'Hide password' : 'Show password',
                    icon: Icon(_show ? Icons.visibility_off_outlined : Icons.visibility_outlined),
                    onPressed: () => setState(() => _show = !_show),
                  ),
                ),
                obscureText: !_show,
                autofillHints: const [AutofillHints.newPassword],
                onSubmitted: (_) => unawaited(_save()),
              ),
            ],
          ),
        ),
        const SizedBox(height: 32),
        FilledButton(
          style: big,
          onPressed: _busy ? null : () => unawaited(_save()),
          child: _busy ? const LoadingIndicator(size: 32) : const Text('Save and sign in'),
        ),
      ];
    }
    return AuthLayout(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: children),
    );
  }
}
