import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../state/providers.dart';
import 'auth_layout.dart';
import 'expressive.dart';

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
      child: AutofillGroup(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Welcome back', style: theme.textTheme.headlineMedium),
            const SizedBox(height: 8),
            Text(
              'Sign in to your household’s notes.',
              style: theme.textTheme.bodyLarge?.copyWith(color: scheme.onSurfaceVariant),
            ),
            const SizedBox(height: 20),
            // which server, as a chip: tap it to sign in somewhere else
            Align(
              alignment: AlignmentDirectional.centerStart,
              child: InputChip(
                avatar: const Icon(Icons.dns_outlined),
                label: Text(host == null || host.isEmpty ? 'Choose a server' : host),
                tooltip: 'Change server',
                selected: _changeServer,
                showCheckmark: false,
                onPressed: () => setState(() => _changeServer = !_changeServer),
              ),
            ),
            AnimatedSize(
              duration: Durations.medium2,
              curve: Easing.emphasizedDecelerate,
              child: _changeServer
                  ? Padding(
                      padding: const EdgeInsets.only(top: 16),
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
            const SizedBox(height: 24),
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
            const SizedBox(height: 32),
            FilledButton(
              style: authButton(context),
              onPressed: _busy ? null : _signIn,
              child: _busy ? const LoadingIndicator(size: 32) : const Text('Sign in'),
            ),
            const SizedBox(height: 24),
            Text(
              'New here? Ask someone in your household to invite you.',
              textAlign: TextAlign.center,
              style: theme.textTheme.bodyMedium?.copyWith(color: scheme.onSurfaceVariant),
            ),
          ],
        ),
      ),
    );
  }
}
