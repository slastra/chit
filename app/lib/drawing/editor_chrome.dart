part of 'editor.dart';

/// Compact M3 Expressive floating pill container for top canvas controls.
class _FloatingPill extends StatelessWidget {
  const _FloatingPill({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Material(
      color: scheme.surfaceContainer,
      elevation: 2,
      shadowColor: scheme.shadow,
      shape: const StadiumBorder(),
      clipBehavior: Clip.antiAlias,
      child: SizedBox(
        height: 48,
        child: Padding(padding: const EdgeInsets.symmetric(horizontal: 4), child: child),
      ),
    );
  }
}

/// A tool button in the floating drawing toolbar: shows its Material Symbol
/// and, for brushes, a subtle ink color indicator bar underneath.
class _ToolButton extends StatelessWidget {
  const _ToolButton({required this.tool, required this.selected, required this.onPressed, this.inkColor});
  final DrawTool tool;
  final bool selected;
  final Color? inkColor;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return IconButton(
      tooltip: tool.label,
      isSelected: selected,
      style: IconButton.styleFrom(
        backgroundColor: selected ? scheme.secondaryContainer : null,
        foregroundColor: selected ? scheme.onSecondaryContainer : null,
      ),
      onPressed: onPressed,
      icon: Stack(
        clipBehavior: Clip.none,
        alignment: Alignment.center,
        children: [
          SymbolIcon(selected ? tool.selectedIcon : tool.icon),
          if (inkColor case final ink?)
            Positioned(
              bottom: -5,
              child: Container(
                width: selected ? 14 : 8,
                height: 3,
                decoration: BoxDecoration(
                  color: tool == DrawTool.highlighter ? ink.withValues(alpha: 0.7) : ink,
                  borderRadius: BorderRadius.circular(2),
                  border: Border.all(color: scheme.outlineVariant.withValues(alpha: 0.5), width: 0.5),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// M3 Expressive connected pill selector for brush stroke widths.
class _SizeGroup extends StatelessWidget {
  const _SizeGroup({
    required this.sizes,
    required this.selected,
    required this.color,
    required this.brush,
    required this.onSelected,
  });
  final List<double> sizes;
  final double selected;
  final Color color;
  final Brush brush;
  final ValueChanged<double> onSelected;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final dotColor = brush == Brush.highlighter ? color.withValues(alpha: 0.65) : color;
    return Row(
      mainAxisSize: MainAxisSize.min,
      spacing: 2,
      children: [
        for (final (i, size) in sizes.indexed)
          _SizeSegment(
            index: i,
            first: i == 0,
            last: i == sizes.length - 1,
            selected: size == selected,
            dotDiameter: 5.0 + i * 3.8,
            dotColor: dotColor,
            outline: scheme.outlineVariant,
            onTap: () => onSelected(size),
          ),
      ],
    );
  }
}

class _SizeSegment extends StatefulWidget {
  const _SizeSegment({
    required this.index,
    required this.first,
    required this.last,
    required this.selected,
    required this.dotDiameter,
    required this.dotColor,
    required this.outline,
    required this.onTap,
  });
  final int index;
  final bool first;
  final bool last;
  final bool selected;
  final double dotDiameter;
  final Color dotColor;
  final Color outline;
  final VoidCallback onTap;

  @override
  State<_SizeSegment> createState() => _SizeSegmentState();
}

class _SizeSegmentState extends State<_SizeSegment> {
  bool _pressed = false;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final on = widget.selected;
    const outer = 20.0;
    final targetInner = on ? outer : (_pressed ? 4.0 : 8.0);
    return Semantics(
      button: true,
      selected: on,
      label: 'Size ${widget.index + 1}',
      child: SpringValue(
        target: targetInner,
        spring: Springs.expressiveFastSpatial,
        builder: (context, inner) {
          final r = Radius.circular(inner.clamp(0.0, outer));
          const end = Radius.circular(outer);
          final shape = RoundedRectangleBorder(
            borderRadius: BorderRadiusDirectional.horizontal(
              start: on || widget.first ? end : r,
              end: on || widget.last ? end : r,
            ).resolve(Directionality.of(context)),
          );
          return SpringValue(
            target: on ? 1 : 0,
            spring: Springs.expressiveFastEffects,
            builder: (context, t) => Container(
              width: 48,
              height: 40,
              decoration: ShapeDecoration(
                color: Color.lerp(scheme.surfaceContainerHigh, scheme.secondaryContainer, t.clamp(0.0, 1.0)),
                shape: shape,
              ),
              clipBehavior: Clip.antiAlias,
              child: Material(
                type: MaterialType.transparency,
                child: InkWell(
                  onTap: widget.onTap,
                  onHighlightChanged: (v) {
                    if (v != _pressed) setState(() => _pressed = v);
                  },
                  child: Center(
                    child: Container(
                      width: widget.dotDiameter,
                      height: widget.dotDiameter,
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        color: widget.dotColor,
                        border: Border.all(color: widget.outline.withValues(alpha: 0.45), width: 0.75),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          );
        },
      ),
    );
  }
}

/// The current ink: a dot of its color, as wide as its size reads.
class _InkDot extends StatelessWidget {
  const _InkDot({required this.color, required this.size, required this.brush, required this.outline});
  final Color color;
  final double size;
  final Brush brush;
  final Color outline;

  @override
  Widget build(BuildContext context) {
    final all = sizes[brush]!;
    final step = all.indexOf(size).clamp(0, all.length - 1);
    final across = 10.0 + step * 3;
    return SizedBox.square(
      dimension: 24,
      child: Center(
        child: Container(
          width: across,
          height: across,
          decoration: BoxDecoration(
            color: brush == Brush.highlighter ? color.withValues(alpha: 0.6) : color,
            shape: BoxShape.circle,
            border: Border.all(color: outline, width: 1),
          ),
        ),
      ),
    );
  }
}

class _Swatch extends StatelessWidget {
  const _Swatch({
    required this.color,
    required this.selected,
    required this.outline,
    required this.ring,
    required this.onTap,
    this.adaptive = false,
    this.size = 36,
  });
  final Color color;
  final bool selected;
  final bool adaptive;
  final Color outline, ring;
  final VoidCallback onTap;
  final double size;

  @override
  Widget build(BuildContext context) => Semantics(
    button: true,
    selected: selected,
    label: adaptive ? 'Adaptive ink' : 'Ink color',
    child: InkResponse(
      onTap: onTap,
      radius: size * 0.65,
      child: SpringValue(
        target: selected ? 1 : 0,
        spring: Springs.expressiveFastSpatial,
        builder: (context, t) => Container(
          width: size,
          height: size,
          padding: EdgeInsets.all(2.5 * t.clamp(0.0, 1.2) + 1.5),
          decoration: BoxDecoration(
            shape: BoxShape.circle,
            border: Border.all(color: selected ? ring : Colors.transparent, width: 2),
          ),
          child: Container(
            decoration: BoxDecoration(
              color: color,
              shape: BoxShape.circle,
              border: Border.all(color: outline.withValues(alpha: 0.7)),
            ),
            child: selected
                ? Icon(
                    Icons.check,
                    size: size * 0.44,
                    color: ThemeData.estimateBrightnessForColor(color) == Brightness.dark ? Colors.white : Colors.black,
                  )
                : null,
          ),
        ),
      ),
    ),
  );
}

/// The overflow menu: the paper, resetting view, clearing the page, and
/// leaving without saving.
class _MoreMenu extends StatelessWidget {
  const _MoreMenu({
    required this.paper,
    required this.onPaper,
    required this.onResetView,
    required this.onClear,
    required this.onDiscard,
    this.onOpen,
  });
  final Paper? paper;
  final ValueChanged<Paper>? onPaper;
  final VoidCallback? onResetView;
  final VoidCallback? onClear;
  final VoidCallback onDiscard;
  final VoidCallback? onOpen;

  @override
  Widget build(BuildContext context) => MenuAnchor(
    style: segmentedMenuStyle,
    builder: (context, ctl, _) => IconButton(
      tooltip: 'More',
      icon: const Icon(Icons.more_vert),
      onPressed: () {
        if (ctl.isOpen) {
          ctl.close();
        } else {
          onOpen?.call();
          ctl.open();
        }
      },
    ),
    menuChildren: [
      SegmentedMenu(
        groups: [
          if (onPaper case final set?)
            [
              for (final p in Paper.values)
                SegmentedMenuItem(
                  icon: switch (p) {
                    Paper.plain => Icons.crop_portrait,
                    Paper.dots => Icons.grain,
                    Paper.lines => Icons.reorder,
                    Paper.grid => Icons.grid_on,
                  },
                  label: '${p.label} paper',
                  selected: p == paper,
                  onPressed: () => set(p),
                ),
            ],
          [
            if (onResetView != null)
              SegmentedMenuItem(icon: Icons.fit_screen_outlined, label: 'Reset view', onPressed: onResetView),
            if (onClear != null)
              SegmentedMenuItem(icon: Icons.layers_clear_outlined, label: 'Clear page', onPressed: onClear!),
            SegmentedMenuItem(icon: Icons.delete_outline, label: 'Discard changes', onPressed: onDiscard),
          ],
        ],
      ),
    ],
  );
}
