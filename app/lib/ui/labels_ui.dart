import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/labels.dart';
import '../core/protocol.dart';
import '../data/replica.dart';
import '../data/sync.dart';
import '../state/providers.dart';
import 'expressive.dart';
import 'feedback.dart';
import 'layout.dart';
import 'theme.dart';

/// Creates a label called [name] (or finds the one already called that) and
/// returns its id; null when the name is empty or nobody is signed in.
String? _ensureLabel(WidgetRef ref, String name) {
  final clean = labelName(name);
  final engine = ref.read(engineProvider);
  if (clean.isEmpty || engine == null) return null;
  final lib = ref.read(libraryProvider).value ?? Library.empty;
  if (labelNamed(lib.labels, clean) case final existing?) return existing.id;
  final id = randomId();
  unawaited(engine.edit([engine.op(Collections.labels, id, 'name', clean)]));
  return id;
}

/// Turns [label] on or off for [notes], sending only the notes that change.
void _setLabel(WidgetRef ref, Iterable<String> notes, String label, {required bool on}) {
  final engine = ref.read(engineProvider);
  final lib = ref.read(libraryProvider).value;
  if (engine == null || lib == null) return;
  final changes = toggleLabel({for (final n in notes) n: lib.stateOf(n).labels}, label, on: on);
  if (changes.isEmpty) return;
  unawaited(
    engine.edit([
      for (final MapEntry(key: note, value: ids) in changes.entries)
        engine.op(Collections.noteState, note, 'labels', ids),
    ]),
  );
}

/// Applies [s] (or [chosenLabelId] when another label was picked) using normal
/// ops, creating the label first when [s] proposes a new name, then reports the
/// answer to the server.
void acceptLabelSuggestion(WidgetRef ref, LabelSuggestion s, {String? chosenLabelId}) {
  final engine = ref.read(engineProvider);
  final lib = ref.read(libraryProvider).value;
  if (engine == null || lib == null) return;
  final ops = <Op>[];
  var labelId = chosenLabelId ?? s.label;
  if (labelId.isEmpty && s.name.isNotEmpty) {
    final clean = labelName(s.name);
    if (clean.isEmpty) return;
    final existing = labelNamed(lib.labels, clean);
    if (existing != null) {
      labelId = existing.id;
    } else {
      labelId = randomId();
      ops.add(engine.op(Collections.labels, labelId, 'name', clean));
    }
  }
  if (labelId.isEmpty) return;
  final changes = toggleLabel({s.note: lib.stateOf(s.note).labels}, labelId, on: true);
  for (final MapEntry(key: note, value: ids) in changes.entries) {
    ops.add(engine.op(Collections.noteState, note, 'labels', ids));
  }
  if (ops.isNotEmpty) unawaited(engine.edit(ops));
  unawaited(engine.answerSuggestion(s, status: 'accepted', label: labelId));
}

/// Dismisses [s] locally and reports the dismissal to the server.
void dismissLabelSuggestion(WidgetRef ref, LabelSuggestion s) {
  final engine = ref.read(engineProvider);
  if (engine == null) return;
  unawaited(engine.answerSuggestion(s, status: 'dismissed'));
}

/// Opens the label picker from a suggestion's "Other…" action, listing
/// [LabelSuggestion.otherLabelIds] first and recording the first label picked
/// as the accepted answer.
Future<void> openSuggestionPicker(BuildContext context, WidgetRef ref, LabelSuggestion s) {
  var answered = false;
  return showLabelPicker(
    context,
    [s.note],
    suggested: s.otherLabelIds,
    onPicked: (labelId) {
      if (answered) return;
      answered = true;
      unawaited(ref.read(engineProvider)?.answerSuggestion(s, status: 'accepted', label: labelId));
    },
  );
}

/// Inline, non-modal suggestion prompt shown on a note card or note page:
/// "Label as Recipes? ✓ / Other…" (or "New label \"Travel\"?").
class LabelSuggestionBar extends StatelessWidget {
  const LabelSuggestionBar({
    super.key,
    required this.labelName,
    required this.isNew,
    required this.onAccept,
    required this.onOther,
    required this.onDismiss,
    this.ink,
    this.compact = false,
  });

  final String labelName;
  final bool isNew;
  final VoidCallback onAccept;
  final VoidCallback onOther;
  final VoidCallback onDismiss;
  final Color? ink;
  final bool compact;

  String get _prompt => isNew ? 'New label "$labelName"?' : 'Label as $labelName?';

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final fg = ink ?? (compact ? scheme.onSurface : scheme.onSecondaryContainer);
    final muted = fg.withValues(alpha: 0.72);
    // New-label offers appear more quietly than matches for existing labels.
    final promptColor = isNew ? muted : fg;
    final pillBg = isNew ? Colors.transparent : fg.withValues(alpha: 0.14);
    final pillShape = StadiumBorder(
      side: isNew ? BorderSide(color: fg.withValues(alpha: 0.32)) : BorderSide.none,
    );
    final icon = isNew ? Icons.new_label_outlined : Icons.label_outline;
    final acceptTip = isNew ? 'Create and apply "$labelName"' : 'Label as $labelName';

    Widget acceptButton() => Tooltip(
      message: acceptTip,
      child: Semantics(
        button: true,
        label: acceptTip,
        child: Material(
          color: pillBg,
          shape: pillShape,
          clipBehavior: Clip.antiAlias,
          child: InkWell(
            onTap: onAccept,
            customBorder: pillShape,
            child: ConstrainedBox(
              constraints: const BoxConstraints(minWidth: 36, minHeight: 32),
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                child: Icon(Icons.check, size: 16, color: promptColor),
              ),
            ),
          ),
        ),
      ),
    );

    Widget otherButton() => Tooltip(
      message: 'Choose another label',
      child: Material(
        type: MaterialType.transparency,
        shape: const StadiumBorder(),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onOther,
          customBorder: const StadiumBorder(),
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: 32),
            child: Center(
              widthFactor: 1,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                child: Text('Other…', style: theme.textTheme.labelMedium?.copyWith(color: muted)),
              ),
            ),
          ),
        ),
      ),
    );

    Widget dismissButton() => Tooltip(
      message: 'Dismiss suggestion',
      child: Semantics(
        button: true,
        label: 'Dismiss suggestion',
        child: Material(
          type: MaterialType.transparency,
          shape: const CircleBorder(),
          clipBehavior: Clip.antiAlias,
          child: InkWell(
            onTap: onDismiss,
            customBorder: const CircleBorder(),
            child: SizedBox(
              width: 32,
              height: 32,
              child: Center(child: Icon(Icons.close, size: 16, color: muted)),
            ),
          ),
        ),
      ),
    );

    if (compact) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(12, 8, 6, 8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                Icon(icon, size: 15, color: muted),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    _prompt,
                    style: theme.textTheme.labelMedium?.copyWith(color: promptColor),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                dismissButton(),
              ],
            ),
            const SizedBox(height: 4),
            Wrap(
              spacing: 4,
              runSpacing: 4,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [acceptButton(), otherButton()],
            ),
          ],
        ),
      );
    }

    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Material(
        color: scheme.secondaryContainer,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        clipBehavior: Clip.antiAlias,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(14, 6, 6, 6),
          child: Row(
            children: [
              Icon(icon, size: 18, color: muted),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  _prompt,
                  style: theme.textTheme.bodyMedium?.copyWith(color: promptColor),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: 8),
              acceptButton(),
              const SizedBox(width: 4),
              otherButton(),
              dismissButton(),
            ],
          ),
        ),
      ),
    );
  }
}

/// Labels [notes]: a checkbox per label (a dash where only some of the
/// notes have it), a filter, and creating a label from what was typed. A
/// dialog on expanded windows, a bottom sheet on compact ones. Each change
/// applies as it is made. When [suggested] is given, those labels appear first
/// before the rest. [onPicked] fires when a label is turned on or created.
Future<void> showLabelPicker(
  BuildContext context,
  List<String> notes, {
  List<String> suggested = const [],
  ValueChanged<String>? onPicked,
}) {
  return showAdaptive<void>(
    context,
    maxWidth: 400,
    maxHeight: 560,
    build: (_, _) => _LabelPicker(notes: notes, suggested: suggested, onPicked: onPicked),
  );
}

class _LabelPicker extends ConsumerStatefulWidget {
  const _LabelPicker({required this.notes, this.suggested = const [], this.onPicked});
  final List<String> notes;
  final List<String> suggested;
  final ValueChanged<String>? onPicked;

  @override
  ConsumerState<_LabelPicker> createState() => _LabelPickerState();
}

class _LabelPickerState extends ConsumerState<_LabelPicker> {
  final _filter = TextEditingController();

  @override
  void dispose() {
    _filter.dispose();
    super.dispose();
  }

  void _create() {
    final id = _ensureLabel(ref, _filter.text);
    if (id == null) return;
    // the label's record and the notes' lists go out together, in order
    _setLabel(ref, widget.notes, id, on: true);
    widget.onPicked?.call(id);
    _filter.clear();
    setState(() {});
  }

  void _toggle(Library lib, Label l) {
    final on = labelState([for (final n in widget.notes) lib.stateOf(n).labels], l.id) != true;
    _setLabel(ref, widget.notes, l.id, on: on);
    if (on) widget.onPicked?.call(l.id);
  }

  Widget _tile(Library lib, Label l) => CheckboxListTile(
    controlAffinity: ListTileControlAffinity.leading,
    tristate: true,
    value: labelState([for (final n in widget.notes) lib.stateOf(n).labels], l.id),
    // a dash (some of the notes) checks it for all of them
    onChanged: (_) => _toggle(lib, l),
    title: Text(l.name),
  );

  Set<int> _selectedIndices(Library lib, List<Label> list) => {
    for (final (i, l) in list.indexed)
      if (labelState([for (final n in widget.notes) lib.stateOf(n).labels], l.id) == true) i,
  };

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final lib = ref.watch(libraryProvider).value ?? Library.empty;
    final typed = labelName(_filter.text);
    final q = typed.toLowerCase();
    final shown = [
      for (final l in lib.labels)
        if (q.isEmpty || l.name.toLowerCase().contains(q)) l,
    ];
    final byId = {for (final l in lib.labels) l.id: l};
    final suggestedList = q.isNotEmpty
        ? const <Label>[]
        : [for (final id in widget.suggested) ?byId[id]];
    final suggestedIds = {for (final l in suggestedList) l.id};
    final restList = suggestedList.isEmpty ? shown : [for (final l in shown) if (!suggestedIds.contains(l.id)) l];
    final canCreate = typed.isNotEmpty && labelNamed(lib.labels, typed) == null;
    Widget sectionHeader(String label) => Padding(
      padding: const EdgeInsets.fromLTRB(24, 12, 24, 6),
      child: Text(label, style: theme.textTheme.titleSmall?.copyWith(color: theme.colorScheme.primary)),
    );
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 16, 24, 8),
          child: Text(
            widget.notes.length == 1 ? 'Label note' : 'Label notes',
            style: theme.textTheme.headlineSmallEmphasized,
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
          child: TextField(
            controller: _filter,
            autofocus: isExpanded(context),
            textCapitalization: TextCapitalization.sentences,
            decoration: const InputDecoration(
              hintText: 'Enter label name',
              prefixIcon: Icon(Icons.search),
              border: OutlineInputBorder(),
            ),
            onChanged: (_) => setState(() {}),
            // Enter creates what was typed, and stays for the next
            onEditingComplete: () => canCreate ? _create() : null,
          ),
        ),
        Flexible(
          child: ListView(
            shrinkWrap: true,
            padding: const EdgeInsets.only(bottom: 8),
            children: [
              if (suggestedList.isNotEmpty) ...[
                sectionHeader('Suggested'),
                SegmentedList(
                  selected: _selectedIndices(lib, suggestedList),
                  children: [for (final l in suggestedList) _tile(lib, l)],
                ),
                if (restList.isNotEmpty) sectionHeader('All labels'),
              ],
              if (restList.isNotEmpty || canCreate)
                SegmentedList(
                  selected: _selectedIndices(lib, restList),
                  children: [
                    for (final l in restList) _tile(lib, l),
                    if (canCreate)
                      ListTile(leading: const Icon(Icons.add), title: Text('Create "$typed"'), onTap: _create),
                  ],
                ),
              if (shown.isEmpty && !canCreate)
                Padding(
                  padding: const EdgeInsets.all(24),
                  child: Text(
                    'No labels yet. Type a name to make one.',
                    style: theme.textTheme.bodyMedium?.copyWith(color: theme.colorScheme.onSurfaceVariant),
                  ),
                ),
            ],
          ),
        ),
        // a dialog ends with its actions; a sheet is dismissed by its handle
        if (isExpanded(context))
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

/// Creating, renaming and deleting labels: a basic dialog on expanded
/// windows, a full-screen one on compact ones (Material's pattern for a
/// dialog with a form).
Future<void> showEditLabels(BuildContext context) => showAdaptive<void>(
  context,
  compact: CompactForm.fullscreen,
  maxWidth: 400,
  maxHeight: 600,
  build: (_, inDialog) => _EditLabels(fullscreen: !inDialog),
);

class _EditLabels extends ConsumerStatefulWidget {
  const _EditLabels({required this.fullscreen});
  final bool fullscreen;

  @override
  ConsumerState<_EditLabels> createState() => _EditLabelsState();
}

class _EditLabelsState extends ConsumerState<_EditLabels> {
  final _new = TextEditingController();

  @override
  void dispose() {
    _new.dispose();
    super.dispose();
  }

  void _create() {
    final lib = ref.read(libraryProvider).value ?? Library.empty;
    final name = labelName(_new.text);
    if (name.isEmpty) return;
    if (labelNamed(lib.labels, name) != null) {
      showMessage('There is already a label called $name');
      return;
    }
    _ensureLabel(ref, name);
    _new.clear();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final lib = ref.watch(libraryProvider).value ?? Library.empty;
    final list = ListView(
      shrinkWrap: !widget.fullscreen,
      padding: const EdgeInsets.symmetric(vertical: 8),
      children: [
        // a new label: the field, and a check to keep it
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
          child: TextField(
            controller: _new,
            autofocus: lib.labels.isEmpty,
            textCapitalization: TextCapitalization.sentences,
            decoration: InputDecoration(
              hintText: 'Create new label',
              prefixIcon: const Icon(Icons.add),
              border: const OutlineInputBorder(),
              suffixIcon: ValueListenableBuilder<TextEditingValue>(
                valueListenable: _new,
                builder: (_, v, _) => IconButton(
                  tooltip: 'Create label',
                  icon: const Icon(Icons.check),
                  onPressed: labelName(v.text).isEmpty ? null : _create,
                ),
              ),
            ),
            // Enter keeps the field, to make several in a row
            onEditingComplete: _create,
          ),
        ),
        const SizedBox(height: 8),
        SegmentedList(
          children: [for (final l in lib.labels) _LabelRow(key: ValueKey(l.id), label: l)],
        ),
      ],
    );
    if (widget.fullscreen) {
      final scheme = theme.colorScheme;
      return Scaffold(
        backgroundColor: scheme.surfaceContainer,
        appBar: AppBar(
          backgroundColor: WidgetStateColor.resolveWith(
            (s) => s.contains(WidgetState.scrolledUnder) ? scheme.surfaceContainerHigh : scheme.surfaceContainer,
          ),
          leading: IconButton(tooltip: 'Close', icon: const Icon(Icons.close), onPressed: () => Navigator.pop(context)),
          title: const Text('Edit labels'),
        ),
        body: list,
      );
    }
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 24, 24, 8),
          child: Text('Edit labels', style: theme.textTheme.headlineSmallEmphasized),
        ),
        Flexible(child: list),
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 8, 24, 24),
          child: Align(
            alignment: Alignment.centerRight,
            child: TextButton(onPressed: () => Navigator.pop(context), child: const Text('Done')),
          ),
        ),
      ],
    );
  }
}

/// One label, renamed in place (kept when the field is left or submitted)
/// and deleted after asking.
class _LabelRow extends ConsumerStatefulWidget {
  const _LabelRow({super.key, required this.label});
  final Label label;

  @override
  ConsumerState<_LabelRow> createState() => _LabelRowState();
}

class _LabelRowState extends ConsumerState<_LabelRow> {
  late final _name = TextEditingController(text: widget.label.name);
  final _focus = FocusNode();
  SyncEngine? _engine;
  Library? _library;

  @override
  void initState() {
    super.initState();
    _focus.addListener(() {
      if (!_focus.hasFocus) _rename();
    });
  }

  @override
  void didUpdateWidget(_LabelRow old) {
    super.didUpdateWidget(old);
    // renamed elsewhere, and not being edited here
    if (!_focus.hasFocus && widget.label.name != _name.text) _name.text = widget.label.name;
  }

  @override
  void dispose() {
    _rename(disposing: true);
    _name.dispose();
    _focus.dispose();
    super.dispose();
  }

  void _rename({bool disposing = false}) {
    final name = labelName(_name.text);
    final l = widget.label;
    if (name == l.name) return;
    final lib = disposing ? (_library ?? Library.empty) : (ref.read(libraryProvider).value ?? Library.empty);
    final clash = labelNamed(lib.labels, name);
    if (name.isEmpty || (clash != null && clash.id != l.id)) {
      if (name.isNotEmpty) showMessage('There is already a label called $name');
      if (!disposing) _name.text = l.name;
      return;
    }
    final engine = disposing ? _engine : ref.read(engineProvider);
    unawaited(engine?.edit([engine.op(Collections.labels, l.id, 'name', name)]));
  }

  Future<void> _delete() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete label?'),
        content: Text('"${widget.label.name}" will be removed from all your notes. The notes themselves stay.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Delete')),
        ],
      ),
    );
    if (ok != true) return;
    final engine = ref.read(engineProvider);
    unawaited(engine?.edit([engine.op(Collections.labels, widget.label.id, 'deleted', true)]));
  }

  @override
  Widget build(BuildContext context) {
    _engine = ref.watch(engineProvider);
    _library = ref.watch(libraryProvider).value;
    return ListTile(
      leading: const Icon(Icons.label_outline),
      title: TextField(
        controller: _name,
        focusNode: _focus,
        decoration: const InputDecoration(border: InputBorder.none, isDense: true),
        onSubmitted: (_) => _rename(),
      ),
      trailing: IconButton(tooltip: 'Delete label', icon: const Icon(Icons.delete_outline), onPressed: _delete),
    );
  }
}
