import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../state/providers.dart';
import 'auth_layout.dart';
import 'expressive.dart';
import 'layout.dart';
import 'theme.dart';

class LoginPage extends ConsumerStatefulWidget {
  const LoginPage({super.key});

  @override
  ConsumerState<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends ConsumerState<LoginPage> {
  // on the web, the server that served the app
  final _server = TextEditingController(text: kIsWeb ? Uri.base.origin : 'https://chit.lastra.us');
  final _email = TextEditingController();
  final _password = TextEditingController();
  // Errors show as the failing field's supporting text, Material's place
  // for them: a refused sign-in under the password, an unreachable server
  // under the server field (which opens to show it).
  String? _error;
  String? _serverError;
  bool _busy = false;

  @override
  void dispose() {
    _server.dispose();
    _email.dispose();
    _password.dispose();
    super.dispose();
  }

  Future<void> _signIn() async {
    setState(() {
      _busy = true;
      _error = null;
      _serverError = null;
    });
    try {
      await ref.read(sessionProvider.notifier).signIn(_server.text.trim(), _email.text, _password.text);
      TextInput.finishAutofillContext(); // offer to save the password
    } on ApiError catch (e) {
      setState(() => _error = e.message);
    } catch (_) {
      setState(() {
        _changeServer = true;
        _serverError = "Can't reach this server";
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  bool _changeServer = false;
  bool _show = false;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final host = Uri.tryParse(_server.text.trim())?.host;
    return AuthLayout(
      title: 'Sign in',
      subtitle: 'to your household’s notes and lists',
      // which server, as a chip: tap it to sign in somewhere else
      header: InputChip(
        avatar: const Icon(Icons.dns_outlined),
        label: Text(host == null || host.isEmpty ? 'Choose a server' : host),
        tooltip: 'Change server',
        selected: _changeServer,
        showCheckmark: false,
        onPressed: () => setState(() => _changeServer = !_changeServer),
      ),
      body: AutofillGroup(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            AnimatedSize(
              duration: Durations.medium2,
              curve: Easing.emphasizedDecelerate,
              child: _changeServer
                  ? Padding(
                      padding: const EdgeInsets.only(bottom: 16),
                      child: TextField(
                        controller: _server,
                        decoration: authField(context, 'Server address', Icons.dns_outlined, error: _serverError),
                        keyboardType: TextInputType.url,
                        autocorrect: false,
                        onChanged: (_) => setState(() {}),
                      ),
                    )
                  : const SizedBox(width: double.infinity),
            ),
            TextField(
              controller: _email,
              decoration: authField(context, 'Email', Icons.alternate_email),
              keyboardType: TextInputType.emailAddress,
              autocorrect: false,
              textInputAction: TextInputAction.next,
              autofillHints: const [AutofillHints.email, AutofillHints.username],
            ),
            const SizedBox(height: 16),
            TextField(
              controller: _password,
              decoration: authField(
                context,
                'Password',
                Icons.key_outlined,
                error: _error,
                suffix: IconButton(
                  tooltip: _show ? 'Hide password' : 'Show password',
                  icon: Icon(_show ? Icons.visibility_off_outlined : Icons.visibility_outlined),
                  onPressed: () => setState(() => _show = !_show),
                ),
              ),
              obscureText: !_show,
              autofillHints: const [AutofillHints.password],
              onSubmitted: (_) => _signIn(),
            ),
          ],
        ),
      ),
      actions: authActions(
        secondary: TextButton(
          onPressed: () => showAdaptive<void>(
            context,
            build: (_, inDialog) =>
                _ForgotForm(server: _server.text.trim(), email: _email.text.trim(), inDialog: inDialog),
          ),
          child: const Text('Forgot password?'),
        ),
        primary: FilledButton(
          onPressed: _busy ? null : _signIn,
          child: _busy ? const LoadingIndicator(size: 24) : const Text('Sign in'),
        ),
      ),
      footnote: Text(
        'New here? Ask someone in your household to invite you.',
        style: theme.textTheme.bodyMedium?.copyWith(color: scheme.onSurfaceVariant),
      ),
    );
  }
}

/// Asks the server to email a reset link. Says the same whether or not the
/// address has an account, as the server does.
class _ForgotForm extends StatefulWidget {
  const _ForgotForm({required this.server, required this.email, required this.inDialog});
  final String server;
  final String email;
  final bool inDialog;

  @override
  State<_ForgotForm> createState() => _ForgotFormState();
}

class _ForgotFormState extends State<_ForgotForm> {
  late final _email = TextEditingController(text: widget.email);
  bool _busy = false;
  bool _sent = false;
  String? _error;

  static final _looksLikeEmail = RegExp(r'^[^@\s]+@[^@\s]+\.[^@\s]+$');

  @override
  void dispose() {
    _email.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final email = _email.text.trim();
    if (!_looksLikeEmail.hasMatch(email)) {
      setState(() => _error = 'Enter your email address');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    final api = ChitApi(server: widget.server);
    try {
      await api.requestPasswordReset(email);
      if (mounted) setState(() => _sent = true);
    } on ApiError catch (e) {
      setState(() => _error = e.message);
    } catch (_) {
      setState(() => _error = "Can't reach the server. Try again in a moment.");
    } finally {
      api.close();
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final email = _email.text.trim();
    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 16, 24, 16),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(_sent ? 'Check your email' : 'Reset your password', style: theme.textTheme.headlineSmallEmphasized),
          const SizedBox(height: 8),
          Text(
            _sent
                ? 'If $email has a chit account, a link to choose a new password is on its way. '
                      'It works for 30 minutes. Check spam if it doesn’t turn up.'
                : 'We’ll email you a link to choose a new one.',
            style: theme.textTheme.bodyMedium?.copyWith(color: scheme.onSurfaceVariant),
          ),
          if (!_sent) ...[
            const SizedBox(height: 24),
            TextField(
              controller: _email,
              autofocus: widget.email.isEmpty,
              enabled: !_busy,
              keyboardType: TextInputType.emailAddress,
              autocorrect: false,
              autofillHints: const [AutofillHints.email],
              decoration: authField(context, 'Email', Icons.alternate_email, error: _error),
              onSubmitted: (_) => _send(),
            ),
          ],
          const SizedBox(height: 24),
          Row(
            mainAxisAlignment: MainAxisAlignment.end,
            spacing: 8,
            children: [
              if (!_sent) ...[
                TextButton(onPressed: () => Navigator.of(context).pop(), child: const Text('Cancel')),
                adaptiveAction(
                  inDialog: widget.inDialog,
                  onPressed: _busy ? null : _send,
                  child: _busy ? const LoadingIndicator(size: 24) : const Text('Send link'),
                ),
              ] else
                adaptiveAction(
                  inDialog: widget.inDialog,
                  onPressed: () => Navigator.of(context).pop(),
                  child: const Text('Done'),
                ),
            ],
          ),
        ],
      ),
    );
  }
}
