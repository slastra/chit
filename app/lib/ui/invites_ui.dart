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

/// The invites this account has out, fetched when something shows them
/// (they are not in the sync log). Refreshed after inviting or cancelling.
final invitesProvider = FutureProvider.autoDispose<List<Invite>>((ref) async {
  final api = ref.watch(engineProvider)?.api;
  if (api == null) return const [];
  return api.invites();
});

/// Invites someone by email, sharing [note] with them when given: the
/// server emails them a link, and the link shows here too, to send another
/// way if the mail goes astray. An email that already has an account just
/// gets the note.
Future<void> showInviteDialog(BuildContext context, {String note = '', String noteTitle = ''}) =>
    showAdaptive<void>(context, build: (_, inDialog) => _InviteForm(note: note, noteTitle: noteTitle, inDialog: inDialog));

class _InviteForm extends ConsumerStatefulWidget {
  const _InviteForm({required this.note, required this.noteTitle, required this.inDialog});
  final String note;
  final String noteTitle;
  final bool inDialog;

  @override
  ConsumerState<_InviteForm> createState() => _InviteFormState();
}

class _InviteFormState extends ConsumerState<_InviteForm> {
  final _email = TextEditingController();
  bool _busy = false;
  String? _error;
  InviteResult? _done;

  @override
  void dispose() {
    _email.dispose();
    super.dispose();
  }

  static final _looksLikeEmail = RegExp(r'^[^@\s]+@[^@\s]+\.[^@\s]+$');

  Future<void> _send() async {
    final email = _email.text.trim();
    if (!_looksLikeEmail.hasMatch(email)) {
      setState(() => _error = 'Enter an email address');
      return;
    }
    final api = ref.read(engineProvider)?.api;
    if (api == null) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final r = await api.invite(email, note: widget.note);
      ref.invalidate(invitesProvider);
      if (mounted) setState(() => _done = r);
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
    final done = _done;
    final email = _email.text.trim();
    final sharing = widget.note.isNotEmpty;

    final noteRef = widget.noteTitle.trim().isEmpty ? 'This note' : '“${widget.noteTitle.trim()}”';
    final noteRefLower = widget.noteTitle.trim().isEmpty ? 'this note' : '“${widget.noteTitle.trim()}”';
    final String title;
    final String body;
    if (done == null) {
      title = sharing ? 'Invite to chit and share' : 'Invite someone';
      body = sharing
          ? 'They’ll get an email with a link to join. $noteRef is shared with them once they do.'
          : 'They’ll get an email with a link to join your chit.';
    } else if (done.existing) {
      title = sharing ? 'Shared' : 'Already here';
      body = sharing
          ? '$email already has a chit account, so $noteRefLower is shared with them now.'
          : '$email already has a chit account. Share a note with them from its Share menu.';
    } else {
      title = done.emailed ? 'Invite sent' : 'Send them this link';
      body = done.emailed
          ? 'We emailed $email a link to join. If it doesn’t turn up, send them the link yourself.'
          : 'The server couldn’t email $email, so send them this link yourself.';
    }

    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 16, 24, 16),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(title, style: theme.textTheme.headlineSmallEmphasized),
          const SizedBox(height: 8),
          Text(body, style: theme.textTheme.bodyMedium?.copyWith(color: scheme.onSurfaceVariant)),
          const SizedBox(height: 24),
          if (done == null)
            TextField(
              controller: _email,
              autofocus: true,
              enabled: !_busy,
              keyboardType: TextInputType.emailAddress,
              autofillHints: const [AutofillHints.email],
              decoration: authField(context, 'Email', Icons.alternate_email, error: _error),
              onSubmitted: (_) => _send(),
            )
          else if (done.link.isNotEmpty)
            // the link, to copy: works for a week, once
            DecoratedBox(
              decoration: BoxDecoration(
                color: scheme.surfaceContainerHighest,
                borderRadius: BorderRadius.circular(12),
              ),
              child: Padding(
                padding: const EdgeInsets.fromLTRB(16, 8, 8, 8),
                child: Row(
                  children: [
                    Expanded(
                      child: SelectableText(
                        done.link,
                        maxLines: 2,
                        style: theme.textTheme.bodyMedium?.copyWith(color: scheme.onSurfaceVariant),
                      ),
                    ),
                    IconButton(
                      tooltip: 'Copy link',
                      icon: const Icon(Icons.content_copy),
                      onPressed: () async {
                        await Clipboard.setData(ClipboardData(text: done.link));
                        showMessage('Link copied');
                      },
                    ),
                  ],
                ),
              ),
            ),
          if (done != null && done.link.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              'The link works once, for 7 days.',
              style: theme.textTheme.bodySmall?.copyWith(color: scheme.onSurfaceVariant),
            ),
          ],
          const SizedBox(height: 24),
          Row(
            mainAxisAlignment: MainAxisAlignment.end,
            spacing: 8,
            children: [
              if (done == null) ...[
                TextButton(onPressed: () => Navigator.of(context).pop(), child: const Text('Cancel')),
                adaptiveAction(
                  inDialog: widget.inDialog,
                  onPressed: _busy ? null : () => unawaited(_send()),
                  child: _busy ? const LoadingIndicator(size: 24) : const Text('Send invite'),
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
