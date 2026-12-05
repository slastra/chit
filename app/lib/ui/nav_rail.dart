import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../data/replica.dart';
import '../state/providers.dart';
import 'expressive.dart';
import 'shelf.dart';
import 'labels_ui.dart';
import 'theme.dart';

/// How the navigation rail shows: collapsed (96dp, icons over labels),
/// expanded beside the content, or expanded as a modal over it.
enum RailMode { collapsed, expanded, modal }

/// The app's navigation, as Material 3 Expressive's navigation rail (which
/// replaces the navigation drawer). To Compose's tokens
/// (NavigationRailCollapsed/Expanded/ColorTokens and the item tokens):
///
/// - collapsed: 96dp wide on surface; each item a 56x32 indicator around
///   its icon with a label-medium label 4dp below, items 4dp apart
/// - expanded: 220 to 360dp wide; each item a 56dp pill hugging its icon
///   and label-large label (16dp, icon, 8dp, label, 16dp), 20dp in from
///   the edge, so icons sit on the same line in both forms
/// - modal: the expanded rail on surface container, its end corners large,
///   at elevation level 2
/// - the menu button on the app bar's line; under it the header (the
///   FAB, or the extended FAB when expanded), then the items
/// - the active item: a secondary container indicator, its icon on
///   secondary container, its label secondary; the rest on surface variant
class NavRail extends ConsumerWidget {
  const NavRail({
    super.key,
    required this.mode,
    required this.shelf,
    required this.label,
    required this.onPick,
    required this.onMenu,
    this.header,
  });

  final RailMode mode;
  final Shelf shelf;
  final String? label;
  final void Function(Shelf shelf, [String? label]) onPick;

  /// The menu button: expand, collapse, or close the modal.
  final VoidCallback onMenu;

  /// Under the menu button, above the items: the rail's FAB slot, where
  /// the new-note button goes (Compose's WideNavigationRail header).
  final Widget? header;

  static const collapsedWidth = 96.0;
  static const expandedWidth = 280.0;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    // the labels alone: the rail has nothing to redo for any other change
    final labels = ref.watch(libraryProvider.select((l) => Same(l.value?.labels ?? const <Label>[]))).list;
    final collapsed = mode == RailMode.collapsed;

    void pick(Shelf s, [String? l]) {
      if (mode == RailMode.modal) Navigator.of(context).pop();
      onPick(s, l);
    }

    bool active(Shelf s, [String? l]) => shelf == s && (s != Shelf.labeled || label == l);

    Widget item(Shelf s, {String? id, String? name}) => _RailItem(
      collapsed: collapsed,
      icon: s.icon,
      selectedIcon: s.selectedIcon,
      label: name ?? s.label,
      selected: active(s, id),
      onTap: () => pick(s, id),
    );

    final menu = Padding(
      padding: const EdgeInsetsDirectional.only(start: 24),
      child: Align(
        alignment: AlignmentDirectional.centerStart,
        child: IconButton(
          tooltip: switch (mode) {
            RailMode.collapsed => 'Expand navigation',
            RailMode.expanded => 'Collapse navigation',
            RailMode.modal => 'Close navigation',
          },
          onPressed: onMenu,
          icon: Icon(collapsed ? Icons.menu : Icons.menu_open),
        ),
      ),
    );

    final List<Widget> items;
    if (collapsed) {
      // the shelves, and the label being looked at; the rest of the labels
      // are a tap on the menu button away
      final current = shelf == Shelf.labeled ? labels.where((l) => l.id == label).firstOrNull : null;
      items = [
        item(Shelf.notes),
        item(Shelf.reminders),
        if (current != null) item(Shelf.labeled, id: current.id, name: current.name),
        item(Shelf.archive),
        item(Shelf.trash),
      ];
    } else {
      // section header and divider, on the items' own line
      Widget header(String text) => Padding(
        padding: const EdgeInsetsDirectional.fromSTEB(36, 16, 20, 8),
        child: Text(text, style: theme.textTheme.titleSmall?.copyWith(color: scheme.onSurfaceVariant)),
      );
      const divider = Padding(padding: EdgeInsets.symmetric(horizontal: 20, vertical: 4), child: Divider(height: 8));
      items = [
        item(Shelf.notes),
        item(Shelf.reminders),
        divider,
        if (labels.isNotEmpty) header('Labels'),
        for (final l in labels) item(Shelf.labeled, id: l.id, name: l.name),
        _RailItem(
          collapsed: false,
          icon: labels.isEmpty ? Icons.new_label_outlined : Icons.edit_outlined,
          label: labels.isEmpty ? 'Create label' : 'Edit labels',
          selected: false,
          onTap: () {
            if (mode == RailMode.modal) Navigator.of(context).pop();
            unawaited(showEditLabels(context));
          },
        ),
        divider,
        item(Shelf.archive),
        item(Shelf.trash),
      ];
    }

    final content = SafeArea(
      right: false,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // the token is 44dp, sized to clear a status bar; here the safe
          // area does that, and 12dp puts the menu button on the search
          // bar's center line across the two panes
          const SizedBox(height: 12),
          menu,
          if (header != null) ...[
            const SizedBox(height: 16),
            header!,
            const SizedBox(height: 24),
          ] else
            const SizedBox(height: 40),
          Expanded(
            child: ListView.separated(
              padding: const EdgeInsets.only(bottom: 8),
              itemCount: items.length,
              separatorBuilder: (_, _) => const SizedBox(height: 4),
              itemBuilder: (_, i) => items[i],
            ),
          ),
        ],
      ),
    );

    if (mode == RailMode.modal) {
      return Drawer(
        width: expandedWidth,
        backgroundColor: scheme.surfaceContainer,
        elevation: 3,
        shape: const RoundedRectangleBorder(borderRadius: BorderRadiusDirectional.horizontal(end: Radius.circular(16))),
        child: Semantics(container: true, label: 'Navigation', child: content),
      );
    }
    final width = collapsed ? collapsedWidth : expandedWidth;
    // instant width change: the board lays out once at its final width and
    // its cards glide into place, instead of reflowing every frame across
    // intermediate widths (and fighting a detail pane opening beside it)
    return SizedBox(
      width: width,
      child: Material(
        color: scheme.surface,
        child: Semantics(container: true, label: 'Navigation', child: content),
      ),
    );
  }
}

class _RailItem extends StatefulWidget {
  const _RailItem({
    required this.collapsed,
    required this.icon,
    this.selectedIcon,
    required this.label,
    required this.selected,
    required this.onTap,
  });
  final bool collapsed;
  final IconData icon;
  final IconData? selectedIcon;
  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  State<_RailItem> createState() => _RailItemState();
}

class _RailItemState extends State<_RailItem> {
  bool _hovered = false;
  bool _pressed = false;
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final selected = widget.selected;
    final collapsed = widget.collapsed;
    final overlay = WidgetStateProperty.resolveWith(
      (s) => scheme.onSecondaryContainer.withValues(
        alpha: s.contains(WidgetState.pressed) ? 0.1 : (s.contains(WidgetState.hovered) ? 0.08 : 0.1),
      ),
    );

    return SpringValue(
      target: selected ? 1 : 0,
      spring: Springs.expressiveFastEffects,
      builder: (context, fx) {
        final f = fx.clamp(0.0, 1.0);
        final iconColor = Color.lerp(scheme.onSurfaceVariant, scheme.onSecondaryContainer, f)!;
        final labelColor = Color.lerp(scheme.onSurfaceVariant, scheme.secondary, f)!;
        final bg = Color.lerp(Colors.transparent, scheme.secondaryContainer, f)!;
        final glyph = Icon(selected ? (widget.selectedIcon ?? widget.icon) : widget.icon, size: 24, color: iconColor);
        final stateTint = _pressed
            ? iconColor.withValues(alpha: 0.12)
            : (_focused
                  ? iconColor.withValues(alpha: 0.10)
                  : (_hovered ? iconColor.withValues(alpha: 0.08) : Colors.transparent));

        if (collapsed) {
          // the indicator alone shows the state layer; the whole item takes the tap
          return Semantics(
            button: true,
            selected: selected,
            label: widget.label,
            excludeSemantics: true,
            child: InkWell(
              onTap: widget.onTap,
              onHover: (v) => setState(() => _hovered = v),
              onHighlightChanged: (v) => setState(() => _pressed = v),
              onFocusChange: (v) => setState(() => _focused = v),
              customBorder: const StadiumBorder(),
              overlayColor: const WidgetStatePropertyAll(Colors.transparent),
              child: ConstrainedBox(
                constraints: const BoxConstraints(minHeight: 64),
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 6, horizontal: 4),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      SizedBox(
                        width: 56,
                        height: 32,
                        child: Stack(
                          alignment: Alignment.center,
                          children: [
                            SpringValue(
                              target: selected ? 1 : 0,
                              spring: Springs.expressiveFastSpatial,
                              builder: (context, pill) => Transform.scale(
                                scaleX: pill.clamp(0.0, 1.2),
                                scaleY: 1,
                                child: DecoratedBox(
                                  decoration: ShapeDecoration(shape: const StadiumBorder(), color: bg),
                                  child: const SizedBox(width: 56, height: 32),
                                ),
                              ),
                            ),
                            AnimatedContainer(
                              duration: Durations.short2,
                              width: 56,
                              height: 32,
                              decoration: ShapeDecoration(shape: const StadiumBorder(), color: stateTint),
                            ),
                            glyph,
                          ],
                        ),
                      ),
                      const SizedBox(height: 4),
                      Text(
                        widget.label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        textAlign: TextAlign.center,
                        style: (selected ? theme.textTheme.labelMediumEmphasized : theme.textTheme.labelMedium)
                            ?.copyWith(color: labelColor),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          );
        }
        return Padding(
          padding: const EdgeInsets.symmetric(horizontal: 20),
          child: Align(
            alignment: AlignmentDirectional.centerStart,
            child: Semantics(
              button: true,
              selected: selected,
              child: Material(
                color: bg,
                shape: const StadiumBorder(),
                clipBehavior: Clip.antiAlias,
                child: InkWell(
                  onTap: widget.onTap,
                  overlayColor: overlay,
                  child: SizedBox(
                    height: 56,
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 16),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          glyph,
                          const SizedBox(width: 8),
                          Flexible(
                            child: Text(
                              widget.label,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: (selected ? theme.textTheme.labelLargeEmphasized : theme.textTheme.labelLarge)
                                  ?.copyWith(color: labelColor),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}
