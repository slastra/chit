import 'dart:async';

import 'package:flutter/semantics.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../core/links.dart';
import '../core/reminders.dart';
import '../core/roles.dart';
import '../data/replica.dart';
import '../state/providers.dart';
import 'attachments.dart';
import 'note_routes.dart';
import 'media_player.dart';
import 'check_motion.dart';
import 'note_colors.dart';
import 'people.dart';
import 'haptics.dart';
import 'theme.dart';
import 'labels_ui.dart';
import 'links_ui.dart';
import 'link_preview.dart';

/// A note on the grid: title, the start of the body or the open items, and
/// small marks for pinned, reminder, shared and files. A plain note is an
/// outlined card; a colored one is a filled card in its color's tonal
/// container. Lists check off right on the card.
class NoteCard extends ConsumerStatefulWidget {
  const NoteCard({
    super.key,
    required this.view,
    required this.me,
    this.onMove,
    this.onMoveTop,
    this.selected = false,
    this.selecting = false,
    this.onSelect,
    this.onMenu,
    this.longPressSelects = false,
    this.overhang = 0,
    this.open = false,
    this.present = const [],
    this.foundBy,
    this.suggestion,
    this.onAcceptSuggestion,
    this.onOtherSuggestion,
    this.onDismissSuggestion,
  });

  /// The note and what goes with it. The card rebuilds only when this
  /// changes (or how it sits on the board does): the board keeps the same
  /// widget for an unchanged note.
  final NoteView view;

  /// Who is looking (for whether the note is shared with them).
  final String me;

  /// Moves the note earlier (-1) or later (+1) on the board, and to the
  /// top: Alt+arrows on a focused card, and screen readers' actions. Null
  /// where the board cannot be arranged (archive, trash, a search).
  final void Function(int by)? onMove;
  final VoidCallback? onMoveTop;

  /// Selection on the board: whether this card is selected, whether any
  /// is (a tap then selects rather than opens), and how to toggle it.
  /// Ctrl- or Shift-click toggles too, and the check on the card's top
  /// start corner (shown on the selected cards, and under the mouse).
  final bool selected;
  final bool selecting;
  final VoidCallback? onSelect;

  /// A right click on the card, with where the pointer was (globally).
  final ValueChanged<Offset>? onMenu;

  /// A long press selects (where it doesn't lift the card for a drag).
  final bool longPressSelects;

  /// Room above and to the start of the card, inside this widget's box,
  /// for the selection check that sits on the card's corner (the grid's
  /// [Masonry.overhang]).
  final double overhang;

  /// Who else has the note open right now: a face each at the card's foot,
  /// ringed while they type.
  final List<({String user, bool editing})> present;

  /// Whether this note is the one open in the detail pane beside the board:
  /// its card takes the pane's tone, tying the two together.
  final bool open;

  /// Why a search found this note, when nothing on the card says so (see
  /// [SearchAnswer.why]): a mark at the card's foot.
  final ({String label, String detail})? foundBy;

  /// A pending label suggestion for this note, shown inline at the card's foot
  /// when the note has no labels and isn't in selection mode.
  final ({LabelSuggestion suggestion, String labelName, bool isNew})? suggestion;
  final VoidCallback? onAcceptSuggestion;
  final VoidCallback? onOtherSuggestion;
  final VoidCallback? onDismissSuggestion;

  @override
  ConsumerState<NoteCard> createState() => _NoteCardState();
}

class _NoteCardState extends ConsumerState<NoteCard> {
  static const _itemsShown = 8;

  /// Whether the list was all checked at the last build, to fold the other
  /// items in at the moment the last one is checked off.
  bool? _wasAllDone;

  bool _hover = false;

  @override
  Widget build(BuildContext context) {
    final view = widget.view;
    final note = view.note;
    final theme = Theme.of(context);
    final scheme = noteScheme(note.color, theme.brightness);
    final ink = scheme?.onPrimaryContainer ?? theme.colorScheme.onSurface;
    final faint = ink.withValues(alpha: 0.7);
    final text = theme.textTheme;

    final state = view.state ?? NoteState({'note': note.id});
    final items = view.items;
    final open = items.where((i) => !i.checked).toList();
    final done = items.length - open.length;
    final files = view.attachments;
    final images = files.where((a) => a.isImage).toList();
    // the first video and two audio files play right on the card; the rest
    // are marks in the footer
    final videos = files.where((a) => a.kind == MediaKind.video).toList();
    final audios = files.where((a) => a.kind == MediaKind.audio).toList();
    final playable = {...videos.take(1), ...audios.take(2)};
    final others = files.where((a) => !a.isImage && !playable.contains(a)).toList();
    // one mark per kind of file, counted when there are several
    final kinds = <MediaKind, List<Attachment>>{};
    for (final a in others) {
      (kinds[a.kind] ??= []).add(a);
    }
    final uploading = files.where((a) => !a.isImage && a.pending).firstOrNull;
    final me = widget.me;
    final shared = view.members.isNotEmpty || note.owner != me;
    final reminder = state.reminderDone ? '' : state.reminder;
    final reminderAt = reminder.isEmpty ? null : reminderTime(reminder);

    // a link the note holds, to open from the card itself
    final link = linksIn(note.isList ? items.map((i) => i.text).join('\n') : note.body).firstOrNull;
    // its page's preview stands in for the plain link once it's known
    final preview = watchPreview(ref, link);
    // a body that is only the link (as the new-link menu makes it): the
    // preview says it better
    final trimmed = note.body.trim();
    final bodyIsLink =
        preview != null && !note.isList && !trimmed.contains(RegExp(r'\s')) && linksIn(trimmed).length == 1;
    // the "Empty note" placeholder is for notes with nothing at all: a
    // note of only images or files shows just those
    final showTitle = note.title.isNotEmpty || (note.body.isEmpty && items.isEmpty && files.isEmpty);
    final showBody = !note.isList && note.body.isNotEmpty && !bodyIsLink;
    final hasText = showTitle || showBody || (note.isList && items.isNotEmpty);
    // every item checked: the card shows the whole list, checked off
    final allDone = note.isList && items.isNotEmpty && open.isEmpty;
    final revealing = _wasAllDone == false && allDone;
    _wasAllDone = allDone;
    final lines = allDone ? items.take(_itemsShown).toList() : open.take(_itemsShown).toList();
    final more = (allDone ? items.length : open.length) - _itemsShown;
    final showDone = note.isList && done > 0 && !allDone; // the list says it when all are done
    final labels = view.labels;
    final showSuggestion = !widget.selecting && labels.isEmpty && widget.suggestion != null;
    final hasFooter =
        widget.foundBy != null ||
        note.isSensitive ||
        (link != null && preview == null) ||
        reminderAt != null ||
        labels.isNotEmpty ||
        shared ||
        others.isNotEmpty ||
        uploading != null ||
        (note.isList && more > 0) ||
        showDone;
    final editable = canEdit(roleOf(note, view.members, me));
    final rule = scheme?.onPrimaryContainer.withValues(alpha: 0.16) ?? theme.colorScheme.outlineVariant;

    final select = widget.onSelect;
    final body = InkWell(
      onTap: () {
        final keys = HardwareKeyboard.instance;
        if (select != null &&
            (widget.selecting || keys.isControlPressed || keys.isShiftPressed || keys.isMetaPressed)) {
          select();
        } else {
          unawaited(openNote(context, '/note/${note.id}'));
        }
      },
      onLongPress: widget.longPressSelects ? select : null,
      onSecondaryTapUp: widget.onMenu == null ? null : (d) => widget.onMenu!(d.globalPosition),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // pictures lead the card
          if (images.isNotEmpty) _CardImages(images: images, ink: ink),
          if (videos.isNotEmpty) InlineVideo(videos.first, key: ValueKey(videos.first.id), place: 'card'),
          // content: title, then the text or the open items
          if (hasText)
            Padding(
              padding: EdgeInsets.fromLTRB(16, 16, 16, hasFooter || showSuggestion || preview != null ? 12 : 16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  if (showTitle)
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Expanded(
                          child: Text(
                            note.label.isEmpty ? 'Empty note' : note.label,
                            style: text.titleMediumEmphasized?.copyWith(color: ink),
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        if (state.pinned) Icon(Icons.push_pin, size: 16, color: faint),
                      ],
                    ),
                  if (showBody)
                    Padding(
                      padding: EdgeInsets.only(top: showTitle ? 6 : 0),
                      child: Text(
                        note.body,
                        style: text.bodyMedium?.copyWith(color: ink),
                        maxLines: 10,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  // each line carries its own gap above, so a line folding
                  // away takes its gap with it
                  if (note.isList)
                    for (final (i, it) in lines.indexed)
                      _ItemLine(
                        key: ValueKey(it.id),
                        item: it,
                        ink: ink,
                        topGap: showTitle || i > 0 ? 6 : 0,
                        // the last open item stays put: the list comes back
                        // whole, checked, around it
                        last: !allDone && open.length == 1,
                        enter: revealing,
                        // a viewer's card (or a card in selection mode) shows
                        // the list without checking items off
                        onCheck: editable && !widget.selecting ? () => _check(ref, it) : null,
                      ),
                ],
              ),
            ),
          // the link's page, as Material's media card set into the note
          if (link != null && preview != null)
            Padding(
              padding: EdgeInsets.fromLTRB(12, hasText ? 0 : 12, 12, 12),
              child: LinkPreviewCard(
                link: link,
                preview: preview,
                ink: ink,
                compact: images.isNotEmpty || videos.isNotEmpty,
                // concentric with the card's corners, 12dp in
                radius: (cardRadius(context).topLeft.x - 12).clamp(8.0, 16.0),
              ),
            ),
          // audio plays from the card: a button, its name, its progress
          if (audios.isNotEmpty)
            Padding(
              padding: EdgeInsets.fromLTRB(12, hasText || preview != null ? 0 : 12, 16, 12),
              child: Column(spacing: 4, children: [for (final a in audios.take(2)) CardAudio(a, ink: ink)]),
            ),
          // footer: the note's specifics, below a hairline (Material's card
          // anatomy: a separate bottom region for metadata and actions)
          AnimatedSize(
            duration: Durations.medium2,
            curve: Easing.emphasizedDecelerate,
            alignment: Alignment.topCenter,
            child: !hasFooter
                ? const SizedBox(width: double.infinity)
                : Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Divider(height: 1, thickness: 1, color: rule),
                      Padding(
                        padding: const EdgeInsets.fromLTRB(12, 8, 12, 8),
                        // what the note holds to the start, who shares it to the end
                        child: Row(
                          crossAxisAlignment: CrossAxisAlignment.center,
                          children: [
                            Expanded(
                              child: Wrap(
                                spacing: 8,
                                runSpacing: 8,
                                crossAxisAlignment: WrapCrossAlignment.center,
                                children: [
                                  if (widget.foundBy case final why?)
                                    _Mark(
                                      icon: Icons.manage_search,
                                      label: why.label,
                                      ink: faint,
                                      tooltip: why.detail.isEmpty ? 'Found by what it is about' : why.detail,
                                    ),
                                  if (note.isSensitive)
                                    _Mark(
                                      icon: Icons.lock_outline,
                                      label: 'Sensitive',
                                      ink: faint,
                                      tooltip: 'Kept away from AI',
                                    ),
                                  if (link != null && preview == null)
                                    _Mark(
                                      icon: Icons.link,
                                      label: link.host.replaceFirst(RegExp(r'^www\.'), ''),
                                      ink: faint,
                                      tooltip: 'Open ${linkLabel(link)}',
                                      onTap: widget.selecting ? null : () => unawaited(openLink(link)),
                                    ),
                                  if (reminderAt != null)
                                    _Mark(
                                      icon: Icons.alarm,
                                      label: reminderLabel(reminderAt),
                                      ink: faint,
                                      tooltip: 'Reminder',
                                    ),
                                  // two labels at most; the rest as a count
                                  for (final l in labels.take(2))
                                    _Mark(icon: Icons.label_outline, label: l.name, ink: faint),
                                  if (labels.length > 2)
                                    _Mark(
                                      label: '+${labels.length - 2}',
                                      ink: faint,
                                      tooltip: labels.skip(2).map((l) => l.name).join(', '),
                                    ),
                                  if (note.isList && more > 0) _Mark(label: '$more more', ink: faint),
                                  if (showDone) _Mark(icon: Icons.check, label: '$done checked', ink: faint),
                                  for (final MapEntry(key: kind, value: list) in kinds.entries)
                                    _Mark(
                                      icon: kindIcon(list.first),
                                      label: list.length > 1 ? '${list.length}' : '',
                                      ink: faint,
                                      tooltip: switch (kind) {
                                        MediaKind.pdf => list.length > 1 ? '${list.length} PDFs' : 'PDF',
                                        MediaKind.video => list.length > 1 ? '${list.length} videos' : 'Video',
                                        MediaKind.audio => list.length > 1 ? '${list.length} recordings' : 'Recording',
                                        _ => list.length > 1 ? '${list.length} files' : 'File',
                                      },
                                    ),
                                  if (uploading != null) UploadMark(uploading, size: 14),
                                ],
                              ),
                            ),
                            if (shared) ...[
                              const SizedBox(width: 8),
                              _Sharers(
                                ids: [
                                  if (note.owner != me) note.owner,
                                  for (final m in view.members)
                                    if (m.user != me) m.user,
                                ],
                                ring: scheme?.primaryContainer ?? theme.colorScheme.surface,
                                ink: faint,
                                present: widget.present,
                              ),
                            ],
                          ],
                        ),
                      ),
                    ],
                  ),
          ),
          // inline label suggestion: shown where the note is, never a dialog
          AnimatedSize(
            duration: Durations.medium2,
            curve: Easing.emphasizedDecelerate,
            alignment: Alignment.topCenter,
            child: !showSuggestion
                ? const SizedBox(width: double.infinity)
                : Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Divider(height: 1, thickness: 1, color: rule),
                      LabelSuggestionBar(
                        labelName: widget.suggestion!.labelName,
                        isNew: widget.suggestion!.isNew,
                        ink: ink,
                        compact: true,
                        onAccept: widget.onAcceptSuggestion ?? () {},
                        onOther: widget.onOtherSuggestion ?? () {},
                        onDismiss: widget.onDismissSuggestion ?? () {},
                      ),
                    ],
                  ),
          ),
        ],
      ),
    );
    // The theme's card shape (the desktop's corner radius) has no border, and
    // would erase the outlined card's; put the hairline back on it.
    final corners = cardRadius(context);
    // selected: a 2dp primary outline, and a check on the card's top start
    // corner, half off the card
    final selected = widget.selected;
    final selectedSide = BorderSide(color: theme.colorScheme.primary, width: 2);
    final openSide = BorderSide(color: theme.colorScheme.outline);
    final surface = scheme == null
        ? Card.outlined(
            color: widget.open ? theme.colorScheme.surfaceContainerHigh : theme.colorScheme.surface,
            shape: RoundedRectangleBorder(
              borderRadius: corners,
              side: selected
                  ? selectedSide
                  : (widget.open ? openSide : BorderSide(color: theme.colorScheme.outlineVariant)),
            ),
            child: body,
          )
        : Card.filled(
            color: scheme.primaryContainer,
            shape: RoundedRectangleBorder(
              borderRadius: corners,
              side: selected ? selectedSide : (widget.open ? openSide : BorderSide.none),
            ),
            child: body,
          );
    // where the note's page grows from, and shrinks back to
    final plain = NoteOrigin(
      id: note.id,
      radius: corners.resolve(Directionality.of(context)).topLeft.x,
      child: surface,
    );
    // the check shows on the selected cards, and under the mouse (where a
    // click on it starts or adds to a selection); a touch selects by a long
    // press, then by a tap anywhere on a card
    final showCheck = select != null && (selected || _hover);
    final e = widget.overhang;
    final padded = e == 0
        ? plain
        : Padding(
            padding: EdgeInsetsDirectional.only(top: e, start: e),
            child: plain,
          );
    final card = select == null
        ? padded
        : MouseRegion(
            onEnter: (_) => setState(() => _hover = true),
            onExit: (_) => setState(() => _hover = false),
            child: Stack(
              clipBehavior: Clip.none,
              children: [
                padded,
                // centered 4dp inside the corner: 8dp of its 24 hang off
                PositionedDirectional(
                  top: e + 4 - _SelectCheck.extent / 2,
                  start: e + 4 - _SelectCheck.extent / 2,
                  child: AnimatedSwitcher(
                    duration: Durations.short3,
                    switchInCurve: Easing.emphasizedDecelerate,
                    switchOutCurve: Easing.emphasizedAccelerate,
                    transitionBuilder: (child, a) => ScaleTransition(scale: a, child: child),
                    child: showCheck
                        ? _SelectCheck(selected: selected, onTap: select)
                        : const SizedBox.square(dimension: _SelectCheck.extent),
                  ),
                ),
              ],
            ),
          );
    final move = widget.onMove;
    if (move == null) return card;
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.arrowUp, alt: true): () => move(-1),
        const SingleActivator(LogicalKeyboardKey.arrowDown, alt: true): () => move(1),
      },
      child: Semantics(
        customSemanticsActions: {
          const CustomSemanticsAction(label: 'Move earlier'): () => move(-1),
          const CustomSemanticsAction(label: 'Move later'): () => move(1),
          if (widget.onMoveTop != null) const CustomSemanticsAction(label: 'Move to top'): widget.onMoveTop!,
        },
        child: card,
      ),
    );
  }

  void _check(WidgetRef ref, Item it) {
    final engine = ref.read(engineProvider);
    if (engine == null) return;
    engine.edit([engine.op(Collections.items, it.id, 'checked', true)]);
  }
}

/// An open item on the card. Checked here, its box fills and its text is
/// struck at once; after a beat it folds away, and only then is the edit
/// sent (check_motion.dart).
class _ItemLine extends StatefulWidget {
  const _ItemLine({
    super.key,
    required this.item,
    required this.ink,
    required this.onCheck,
    this.topGap = 6,
    this.last = false,
    this.enter = false,
  });
  final Item item;
  final Color ink;
  final VoidCallback? onCheck;

  /// Space above the line, folded away with it.
  final double topGap;

  /// The list's last open item: checked, it stays where it is (the whole
  /// list returns, checked off, around it) instead of folding away.
  final bool last;

  /// Fold in on arrival (the list just became all checked).
  final bool enter;

  @override
  State<_ItemLine> createState() => _ItemLineState();
}

class _ItemLineState extends State<_ItemLine> {
  bool _checked = false;
  bool _leaving = false;
  bool _sent = false;
  Timer? _beat;

  void _send() {
    if (_sent) return;
    _sent = true;
    widget.onCheck?.call();
  }

  /// Checked already: shown struck through, and not a button.
  bool get _done => widget.item.checked;

  /// A viewer's line: shown as it is, not a button.
  bool get _locked => widget.onCheck == null;

  void _check() {
    if (_checked || _done || _locked) return;
    tick();
    if (MediaQuery.disableAnimationsOf(context)) {
      _send();
      return;
    }
    setState(() => _checked = true);
    _beat = Timer(checkBeat, () {
      if (!mounted) return;
      if (widget.last) {
        _send();
      } else {
        setState(() => _leaving = true);
      }
    });
  }

  @override
  void dispose() {
    // the card went away mid-check (scrolled off, the board changed): the
    // check still counts
    _beat?.cancel();
    if (_checked) _send();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final ink = widget.ink;
    final checked = _checked || _done;
    final style = Theme.of(context).textTheme.bodyMedium?.copyWith(
      color: checked ? ink.withValues(alpha: 0.6) : ink,
      decoration: checked ? TextDecoration.lineThrough : null,
      decorationColor: ink.withValues(alpha: 0.6),
    );
    return Fold(
      leaving: _leaving,
      enter: widget.enter,
      onGone: _send,
      child: Padding(
        // an indented item sits under the one above, as in the editor
        padding: EdgeInsets.only(top: widget.topGap, left: widget.item.indent * 20.0),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            // its own tap target (taller than the glyph, so it is easy to hit),
            // so checking does not open the note
            Semantics(
              button: !_done && !_locked,
              checked: checked,
              label: _done ? widget.item.text : 'Check ${widget.item.text}',
              child: InkResponse(
                onTap: _done || _locked ? null : _check,
                radius: 18,
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(2, 2, 10, 2),
                  child: AnimatedSwitcher(
                    duration: Durations.short3,
                    transitionBuilder: (child, a) => ScaleTransition(scale: a, child: child),
                    child: Icon(
                      checked ? Icons.check_box : Icons.check_box_outline_blank,
                      key: ValueKey(checked),
                      size: 18,
                      color: ink,
                    ),
                  ),
                ),
              ),
            ),
            Expanded(
              child: AnimatedDefaultTextStyle(
                duration: Durations.short3,
                style: style ?? const TextStyle(),
                child: Text(widget.item.text, maxLines: 2, overflow: TextOverflow.ellipsis),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Mark extends StatelessWidget {
  const _Mark({this.icon, this.label = '', required this.ink, this.tooltip, this.onTap});
  final IconData? icon;
  final String label;
  final Color ink;
  final String? tooltip;

  /// A mark that does something (a link opens), rather than tapping
  /// through to the note.
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final mark = Row(
      mainAxisSize: MainAxisSize.min,
      spacing: 4,
      children: [
        if (icon != null) Icon(icon, size: 14, color: ink),
        if (label.isNotEmpty) Text(label, style: Theme.of(context).textTheme.labelMedium?.copyWith(color: ink)),
      ],
    );
    final shown = onTap == null
        ? mark
        : InkWell(
            onTap: onTap,
            borderRadius: BorderRadius.circular(8),
            child: Padding(padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2), child: mark),
          );
    return tooltip == null ? shown : Tooltip(message: tooltip, child: shown);
  }
}

/// A card's images: one at its own shape (up to 240dp tall), or up to three
/// squares in a row, the last counting any more.
class _CardImages extends StatelessWidget {
  const _CardImages({required this.images, required this.ink});
  final List<Attachment> images;
  final Color ink;

  @override
  Widget build(BuildContext context) {
    if (images.length == 1) {
      final a = images.first;
      return ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: 240),
        child: Stack(
          children: [
            AttachmentImage(a, thumb: '1080x0', width: double.infinity, placeholderHeight: 140, ink: ink),
            Positioned(right: 8, bottom: 8, child: UploadMark(a, size: 16, onImage: true)),
          ],
        ),
      );
    }
    final shown = images.take(3).toList();
    final extra = images.length - shown.length;
    return Row(
      spacing: 2,
      children: [
        for (final (i, a) in shown.indexed)
          Expanded(
            child: AspectRatio(
              aspectRatio: 1,
              child: Stack(
                fit: StackFit.expand,
                children: [
                  AttachmentImage(a, thumb: '320x320', ink: ink),
                  if (i == shown.length - 1 && extra > 0)
                    ColoredBox(
                      color: const Color(0x80000000),
                      child: Center(
                        child: Text(
                          '+$extra',
                          style: Theme.of(context).textTheme.titleMedium?.copyWith(color: Colors.white),
                        ),
                      ),
                    ),
                  Positioned(right: 4, bottom: 4, child: UploadMark(a, size: 14, onImage: true)),
                ],
              ),
            ),
          ),
      ],
    );
  }
}

/// Who else is on a shared note: their faces, overlapping, three at most
/// and a count for more; their names on hover.
class _Sharers extends ConsumerWidget {
  const _Sharers({required this.ids, required this.ring, required this.ink, this.present = const []});
  final List<String> ids;
  final Color ring;
  final Color ink;

  /// Those of them in the note right now: first in line, ringed in
  /// primary while they type and in outline while they look.
  final List<({String user, bool editing})> present;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final scheme = Theme.of(context).colorScheme;
    final people = ref.watch(peopleProvider).value ?? const <Person>[];
    final here = {for (final p in present) p.user: p.editing};
    final order = [...ids.where(here.containsKey), ...ids.where((i) => !here.containsKey(i))];
    final shown = order.take(3).toList();
    const r = 11.0;
    final now = [
      for (final p in present)
        if (ids.contains(p.user)) '${nameOf(people, p.user)} is ${p.editing ? 'editing' : 'viewing'}',
    ];
    return Tooltip(
      message: [...now, 'Shared with ${ids.map((i) => nameOf(people, i)).join(', ')}'].join('\n'),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          SizedBox(
            width: r * 2 + (shown.length - 1) * r * 1.3 + 4,
            height: r * 2 + 4,
            child: Stack(
              children: [
                for (final (i, id) in shown.indexed)
                  Positioned(
                    left: i * r * 1.3,
                    child: PersonAvatar(
                      id: id,
                      radius: r,
                      ring: switch (here[id]) {
                        true => scheme.primary,
                        false => scheme.outline,
                        null => ring,
                      },
                    ),
                  ),
              ],
            ),
          ),
          if (ids.length > 3) Text('+${ids.length - 3}', style: Theme.of(context).textTheme.labelMedium?.copyWith(color: ink)),
        ],
      ),
    );
  }
}

/// The selection check on a card's corner: a 24dp disc with a check, ringed
/// in the page's surface so it parts from the card's outline. Primary when
/// its card is selected; a quiet tone when it only offers to select.
class _SelectCheck extends StatelessWidget {
  const _SelectCheck({required this.selected, required this.onTap});
  final bool selected;
  final VoidCallback onTap;

  /// The disc and its 2dp ring.
  static const extent = 28.0;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Tooltip(
      message: selected ? 'Deselect note' : 'Select note',
      child: Semantics(
        button: true,
        checked: selected,
        label: selected ? 'Deselect note' : 'Select note',
        excludeSemantics: true,
        child: MouseRegion(
          cursor: SystemMouseCursors.click,
          child: GestureDetector(
            behavior: HitTestBehavior.opaque,
            onTap: onTap,
            child: Container(
              width: extent,
              height: extent,
              alignment: Alignment.center,
              decoration: BoxDecoration(shape: BoxShape.circle, color: scheme.surface),
              child: AnimatedContainer(
                duration: Durations.short3,
                curve: Easing.standard,
                width: 24,
                height: 24,
                decoration: BoxDecoration(
                  shape: BoxShape.circle,
                  color: selected ? scheme.primary : scheme.surfaceContainerHighest,
                ),
                child: Icon(Icons.check, size: 16, color: selected ? scheme.onPrimary : scheme.onSurfaceVariant),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
