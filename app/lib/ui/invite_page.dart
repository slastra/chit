import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../state/providers.dart';
import 'brand.dart';
import 'expressive.dart';

/// Where an invite link lands (/invite/:token): who asked you, then your
/// name and a password, and you're in. Shaped like the sign-in page.
class InvitePage extends ConsumerStatefulWidget {
  const InvitePage({super.key, required this.token});
  final String token;

  @override
  ConsumerState<InvitePage> createState() => _InvitePageState();
}

class _InvitePageState extends ConsumerState<InvitePage> {
  // the link's own server on the web; the household's elsewhere
  final _server = kIsWeb ? Uri.base.origin : 'https://chit.lastra.us';
  final _name = TextEditingController();
  final _password = TextEditingController();
  late final Future<InviteLookup> _invite;
  bool _busy = false;
  bool _show = false;
  String? _nameError;
  String? _error;

  @override
  void initState() {
    super.initState();
    final api = ChitApi(server: _server);
    _invite = api.lookupInvite(widget.token).whenComplete(api.close);
  }

  @override
  void dispose() {
    _name.dispose();
    _password.dispose();
    super.dispose();
  }

  Future<void> _join() async {
    final name = _name.text.trim();
    setState(() {
      _nameError = name.isEmpty ? 'Enter your name' : null;
      _error = _password.text.length < 8 ? 'Use at least 8 characters' : null;
    });
    if (_nameError != null || _error != null) return;
    setState(() => _busy = true);
    try {
      await ref.read(sessionProvider.notifier).join(_server, widget.token, name, _password.text);
      TextInput.finishAutofillContext(); // offer to save the password
      if (mounted) context.go('/');
    } on ApiError catch (e) {
      setState(() => _error = e.message);
    } catch (_) {
      setState(() => _error = "Can't reach the server. Try again in a moment.");
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final me = ref.watch(sessionProvider).value;
    InputDecoration field(String label, IconData icon, [String? error, Widget? suffix]) => InputDecoration(
      labelText: label,
      prefixIcon: Icon(icon),
      suffixIcon: suffix,
      filled: true,
      errorText: error,
    );
    Widget lead(String text) => Text(
      text,
      textAlign: TextAlign.center,
      style: theme.textTheme.bodyLarge?.copyWith(color: scheme.onSurfaceVariant),
    );
    final big = FilledButton.styleFrom(minimumSize: const Size.fromHeight(56), textStyle: theme.textTheme.titleMedium);

    return Scaffold(
      body: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 400),
            child: FutureBuilder(
              future: _invite,
              builder: (context, snap) {
                final children = <Widget>[const Center(child: ChitTile(size: 96)), const SizedBox(height: 20)];
                if (snap.connectionState != ConnectionState.done) {
                  children.add(const Center(child: LoadingIndicator(size: 48)));
                } else if (snap.data case final inv?) {
                  final who = inv.inviter.isEmpty ? 'Someone' : inv.inviter;
                  children.addAll([
                    Text(
                      inv.note.isEmpty ? '$who invited you to chit' : '$who shared “${inv.note}” with you',
                      textAlign: TextAlign.center,
                      style: theme.textTheme.headlineSmall,
                    ),
                    const SizedBox(height: 8),
                    lead('chit is notes and lists for the people you live with.'),
                    const SizedBox(height: 32),
                    if (me != null) ...[
                      // already signed in here: joining would sign that account out
                      lead(
                        'You’re signed in as ${me.user.display}. This invite is for ${inv.email}; '
                        'sign out first to join with it.',
                      ),
                      const SizedBox(height: 24),
                      FilledButton(
                        style: big,
                        onPressed: () => unawaited(ref.read(sessionProvider.notifier).signOut()),
                        child: const Text('Sign out'),
                      ),
                      const SizedBox(height: 8),
                      TextButton(onPressed: () => context.go('/'), child: const Text('Go to my notes')),
                    ] else
                      AutofillGroup(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            // the account's email, fixed: the invite is for it
                            TextFormField(
                              initialValue: inv.email,
                              enabled: false,
                              decoration: field('Email', Icons.alternate_email),
                              autofillHints: const [AutofillHints.username],
                            ),
                            const SizedBox(height: 12),
                            TextField(
                              controller: _name,
                              decoration: field('Your name', Icons.person_outline, _nameError),
                              textCapitalization: TextCapitalization.words,
                              textInputAction: TextInputAction.next,
                              autofillHints: const [AutofillHints.name],
                            ),
                            const SizedBox(height: 12),
                            TextField(
                              controller: _password,
                              decoration: field(
                                'Choose a password',
                                Icons.key_outlined,
                                _error,
                                IconButton(
                                  tooltip: _show ? 'Hide password' : 'Show password',
                                  icon: Icon(_show ? Icons.visibility_off_outlined : Icons.visibility_outlined),
                                  onPressed: () => setState(() => _show = !_show),
                                ),
                              ).copyWith(helperText: _error == null ? 'At least 8 characters' : null),
                              obscureText: !_show,
                              autofillHints: const [AutofillHints.newPassword],
                              onSubmitted: (_) => _join(),
                            ),
                            const SizedBox(height: 24),
                            FilledButton(
                              style: big,
                              onPressed: _busy ? null : _join,
                              child: _busy ? const LoadingIndicator(size: 32) : const Text('Join chit'),
                            ),
                          ],
                        ),
                      ),
                  ]);
                } else {
                  // expired, used, cancelled, or the server is out of reach
                  final gone = snap.error is ApiError && (snap.error! as ApiError).status == 404;
                  children.addAll([
                    Text(
                      gone ? 'This invite has expired' : "Can't open this invite",
                      textAlign: TextAlign.center,
                      style: theme.textTheme.headlineSmall,
                    ),
                    const SizedBox(height: 8),
                    lead(
                      gone
                          ? 'It was already used, cancelled, or is more than a week old. Ask for a new one.'
                          : "The server didn't answer. Check your connection and open the link again.",
                    ),
                    const SizedBox(height: 32),
                    FilledButton.tonal(
                      style: big,
                      onPressed: () => context.go(me == null ? '/login' : '/'),
                      child: Text(me == null ? 'Sign in instead' : 'Go to my notes'),
                    ),
                  ]);
                }
                return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: children);
              },
            ),
          ),
        ),
      ),
    );
  }
}
