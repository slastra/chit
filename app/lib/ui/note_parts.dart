part of 'note_page.dart';

/// A checklist row. The remove button shows on the row being edited or
/// pointed at, not on every row at once.
class _ItemRow extends StatefulWidget {
  const _ItemRow({
    super.key,
    required this.item,
    required this.editable,
    required this.checked,
    required this.controller,
    required this.focusNode,
    required this.onCheck,
    required this.onChanged,
    required this.onSubmitted,
    required this.onRemove,
    required this.onIndent,
    required this.onRemoveEmpty,
    this.canIndent = false,
    this.handle,
    this.menu,
    this.insertion,
  });

  final Item item;

  /// Indents (true) or brings back out (false): Tab and Shift+Tab, or the
  /// button on the row being edited.
  final ValueChanged<bool> onIndent;

  /// Whether there is an item above this one to indent under (bringing an
  /// already-indented row back out always stays allowed).
  final bool canIndent;

  /// Backspace in the empty row.
  final VoidCallback onRemoveEmpty;

  /// What the row is dragged by, before its checkbox (open items only).
  final Widget? handle;

  /// The note's text-field menu and keyboard insertions, so an item can
  /// take a pasted image too.
  final EditableTextContextMenuBuilder? menu;
  final ContentInsertionConfiguration? insertion;

  /// A viewer sees the list but cannot change it.
  final bool editable;

  /// What the row shows: the item's state, or where it is headed while it
  /// plays its check-off.
  final bool checked;
  final TextEditingController controller;
  final FocusNode focusNode;
  final ValueChanged<bool> onCheck;
  final ValueChanged<String> onChanged;
  final VoidCallback onSubmitted;
  final VoidCallback onRemove;

  @override
  State<_ItemRow> createState() => _ItemRowState();
}

class _ItemRowState extends State<_ItemRow> {
  bool _hover = false;

  @override
  void initState() {
    super.initState();
    widget.focusNode.addListener(_refresh);
  }

  @override
  void dispose() {
    widget.focusNode.removeListener(_refresh);
    super.dispose();
  }

  void _refresh() => setState(() {});

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final it = widget.item;
    final active = _hover || widget.focusNode.hasFocus;
    final editing = widget.editable && widget.focusNode.hasFocus;
    return MouseRegion(
      onEnter: (_) => setState(() => _hover = true),
      onExit: (_) => setState(() => _hover = false),
      child: Padding(
        padding: EdgeInsets.only(left: 4.0 + it.indent * 28),
        child: Row(
          children: [
            ?widget.handle,
            Checkbox(value: widget.checked, onChanged: widget.editable ? (v) => widget.onCheck(v ?? false) : null),
            Expanded(
              // Tab and Shift+Tab indent and bring out; Backspace in an
              // empty row removes it
              child: Focus(
                skipTraversal: true,
                canRequestFocus: false,
                onKeyEvent: (_, e) {
                  if (!widget.editable || e is! KeyDownEvent) return KeyEventResult.ignored;
                  if (e.logicalKey == LogicalKeyboardKey.tab && !widget.checked) {
                    final inward = !HardwareKeyboard.instance.isShiftPressed;
                    if (!inward || widget.canIndent) widget.onIndent(inward);
                    return KeyEventResult.handled;
                  }
                  if (e.logicalKey == LogicalKeyboardKey.backspace && widget.controller.text.isEmpty) {
                    widget.onRemoveEmpty();
                    return KeyEventResult.handled;
                  }
                  return KeyEventResult.ignored;
                },
                child: TextField(
                  readOnly: !widget.editable,
                  contextMenuBuilder: widget.menu,
                  contentInsertionConfiguration: widget.insertion,
                  controller: widget.controller,
                  focusNode: widget.focusNode,
                  style: theme.textTheme.bodyLarge?.copyWith(
                    decoration: widget.checked ? TextDecoration.lineThrough : null,
                    color: widget.checked ? theme.colorScheme.onSurfaceVariant : null,
                  ),
                  decoration: const InputDecoration(hintText: 'List item', isDense: true, border: InputBorder.none),
                  // a long item wraps rather than scrolling out of sight;
                  // still one line of text, so Enter goes to the next item
                  // and a pasted line break becomes a space
                  maxLines: null,
                  keyboardType: TextInputType.text,
                  inputFormatters: [FilteringTextInputFormatter.deny(RegExp(r'[\r\n]+'), replacementString: ' ')],
                  textInputAction: TextInputAction.next,
                  textCapitalization: TextCapitalization.sentences,
                  onChanged: widget.onChanged,
                  onSubmitted: (_) => widget.onSubmitted(),
                ),
              ),
            ),
            // the row being edited can be indented or brought out (no Tab
            // key on a phone)
            if (editing && !widget.checked && (it.indent > 0 || widget.canIndent))
              // part of the field's tap region: a tap here keeps the field
              // (and so this button) rather than closing the keyboard
              TextFieldTapRegion(
                child: IconButton(
                  tooltip: it.indent > 0 ? 'Bring out' : 'Indent',
                  icon: Icon(it.indent > 0 ? Icons.format_indent_decrease : Icons.format_indent_increase),
                  onPressed: () => widget.onIndent(it.indent == 0),
                ),
              ),
            AnimatedOpacity(
              opacity: active ? 1 : 0,
              duration: const Duration(milliseconds: 150),
              child: IconButton(
                tooltip: 'Remove ${it.text}',
                icon: const Icon(Icons.close),
                onPressed: active && widget.editable ? widget.onRemove : null,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Along the bottom, as Material 3 Expressive's docked toolbar (64dp,
/// surface container, 16dp ends): switch note and checklist, the color
/// choice, and when the note was last edited.
class _NoteBar extends StatelessWidget {
  const _NoteBar({
    required this.isList,
    required this.editable,
    required this.inPane,
    required this.color,
    required this.edited,
    required this.onToggleList,
    required this.onColor,
    required this.onAdd,
  });
  final bool isList;

  /// A viewer gets no content tools, only when it was last edited.
  final bool editable;
  final bool inPane;
  final String color;
  final String edited;
  final VoidCallback onToggleList;
  final ValueChanged<String> onColor;
  final ValueChanged<AddSource> onAdd;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final when = DateTime.tryParse(edited.replaceFirst(' ', 'T'))?.toLocal();
    // a docked toolbar (Material 3 Expressive's replacement for the bottom
    // app bar). In the pane it sits on the pane's own container rather than
    // a darker band across its foot
    return DockedToolbar(
      color: inPane ? theme.colorScheme.surface : null,
      children: [
        if (editable) ...[
          IconButton(
            tooltip: isList ? 'Turn into a note' : 'Turn into a checklist',
            isSelected: isList,
            icon: const Icon(Icons.check_box_outlined),
            selectedIcon: const Icon(Icons.check_box),
            onPressed: onToggleList,
          ),
          ColorButton(current: color, onPick: onColor),
          AddButton(onPick: onAdd),
        ],
        const Spacer(),
        if (when != null)
          Text(
            'Edited ${_when(context, when)}',
            style: theme.textTheme.labelMedium?.copyWith(color: theme.colorScheme.onSurfaceVariant),
          ),
      ],
    );
  }

  static String _when(BuildContext context, DateTime d) {
    final time = TimeOfDay.fromDateTime(d).format(context);
    return DateUtils.isSameDay(d, DateTime.now())
        ? time
        : '${MaterialLocalizations.of(context).formatShortMonthDay(d)}, $time';
  }
}

/// A line at the top of a note saying why it cannot be changed (in the
/// trash, shared to read), with what to do about it when there is something:
/// a tonal strip, as a Material banner's message and action.
class _Notice extends StatelessWidget {
  const _Notice({required this.icon, required this.text, this.action, this.onAction});
  final IconData icon;
  final String text;
  final String? action;
  final VoidCallback? onAction;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: Material(
        color: scheme.secondaryContainer,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        child: Padding(
          padding: EdgeInsets.fromLTRB(16, action == null ? 12 : 4, 8, action == null ? 12 : 4),
          child: Row(
            children: [
              Icon(icon, size: 20, color: scheme.onSecondaryContainer),
              const SizedBox(width: 12),
              Expanded(
                child: Text(
                  text,
                  style: Theme.of(context).textTheme.bodyMedium?.copyWith(color: scheme.onSecondaryContainer),
                ),
              ),
              if (action case final a?) TextButton(onPressed: onAction, child: Text(a)),
            ],
          ),
        ),
      ),
    );
  }
}

/// The others in a note: a face each (ringed in primary while they type),
/// and who is typing, in words.
class _Others extends ConsumerWidget {
  const _Others({required this.others});
  final List<({String user, bool editing})> others;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final people = ref.watch(peopleProvider).value ?? const <Person>[];
    String first(String id) => nameOf(people, id).split(' ').first;
    final typing = [
      for (final o in others)
        if (o.editing) first(o.user),
    ];
    final words = typing.isEmpty
        ? (others.length == 1 ? '${first(others.single.user)} is here' : '${others.length} others here')
        : (typing.length == 1 ? '${typing.single} is editing' : '${typing.join(' and ')} are editing');
    // in words when there is room; a narrow bar (the pane, with its
    // actions) keeps the faces, their rings and tooltips saying the same
    return Semantics(
      liveRegion: true,
      label: words,
      excludeSemantics: true,
      child: LayoutBuilder(
        builder: (context, box) {
          final maxFaces = math.max(1, (box.maxWidth / 36).floor()).clamp(1, 3);
          final shown = others.take(maxFaces).toList();
          final fits = box.maxWidth >= 36.0 * shown.length + 8 * words.length;
          final showShort = !fits && typing.isNotEmpty && box.maxWidth >= 36.0 * shown.length + 52;
          return Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              for (final o in shown)
                Padding(
                  padding: const EdgeInsets.only(right: 4),
                  child: Tooltip(
                    message: '${nameOf(people, o.user)} is ${o.editing ? 'editing' : 'viewing'}',
                    child: AnimatedContainer(
                      duration: Durations.short4,
                      padding: const EdgeInsets.all(2),
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        border: Border.all(color: o.editing ? theme.colorScheme.primary : Colors.transparent, width: 2),
                      ),
                      child: PersonAvatar(id: o.user, radius: 12),
                    ),
                  ),
                ),
              // the words if they fit (about 8dp a letter beside 36dp a face);
              // short of that, just that someone is typing when there is room
              if (fits || showShort) ...[
                const SizedBox(width: 4),
                Flexible(
                  child: AnimatedSwitcher(
                    duration: Durations.short4,
                    child: Text(
                      fits ? words : 'editing',
                      key: ValueKey(words),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: theme.textTheme.labelLarge?.copyWith(
                        color: typing.isEmpty ? theme.colorScheme.onSurfaceVariant : theme.colorScheme.primary,
                      ),
                    ),
                  ),
                ),
              ],
            ],
          );
        },
      ),
    );
  }
}
