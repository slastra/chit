import 'package:material_ui/material_ui.dart';

import 'brand.dart';
import 'layout.dart';
import 'theme.dart';

/// The frame around signing in and joining: chit's mark on an expressive
/// shape in the primary container, and the form. On a phone the hero sits
/// on top and the form rises over it on a sheet-like surface; on a wide
/// window they sit side by side, the hero as a large rounded panel.
class AuthLayout extends StatelessWidget {
  const AuthLayout({super.key, required this.child});

  /// The form: a column of the page's headline, fields and actions.
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    if (isExpanded(context)) {
      return Scaffold(
        backgroundColor: scheme.surface,
        body: SafeArea(
          child: Row(
            children: [
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.all(16),
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: scheme.primaryContainer,
                      borderRadius: BorderRadius.circular(28),
                    ),
                    child: const Center(child: _Hero(mark: 200)),
                  ),
                ),
              ),
              SizedBox(
                width: 520,
                child: Center(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.symmetric(horizontal: 56, vertical: 32),
                    child: ConstrainedBox(constraints: const BoxConstraints(maxWidth: 400), child: child),
                  ),
                ),
              ),
            ],
          ),
        ),
      );
    }
    final pad = MediaQuery.paddingOf(context);
    return Scaffold(
      backgroundColor: scheme.primaryContainer,
      body: LayoutBuilder(
        builder: (context, box) {
          final hero = (box.maxHeight * 0.34).clamp(220.0, 320.0);
          return SingleChildScrollView(
            child: ConstrainedBox(
              constraints: BoxConstraints(minHeight: box.maxHeight),
              child: IntrinsicHeight(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    SizedBox(
                      height: hero + pad.top,
                      child: Padding(
                        padding: EdgeInsets.only(top: pad.top),
                        child: const Center(child: _Hero(mark: 104)),
                      ),
                    ),
                    // the form's surface, rising over the hero like a sheet
                    Expanded(
                      child: DecoratedBox(
                        decoration: BoxDecoration(
                          color: scheme.surface,
                          borderRadius: const BorderRadius.vertical(top: Radius.circular(28)),
                        ),
                        child: Padding(
                          padding: EdgeInsets.fromLTRB(24, 32, 24, 24 + pad.bottom),
                          child: Align(
                            alignment: Alignment.topCenter,
                            child: ConstrainedBox(constraints: const BoxConstraints(maxWidth: 440), child: child),
                          ),
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          );
        },
      ),
    );
  }
}

/// A field as the sign-in forms draw it: outlined, rounded to the theme's
/// medium corner, with a leading icon.
InputDecoration authField(
  BuildContext context,
  String label,
  IconData icon, {
  String? error,
  String? helper,
  Widget? suffix,
}) {
  final r = cardRadius(context);
  return InputDecoration(
    labelText: label,
    prefixIcon: Icon(icon),
    suffixIcon: suffix,
    errorText: error,
    helperText: error == null ? helper : null,
    border: OutlineInputBorder(borderRadius: r),
    enabledBorder: OutlineInputBorder(
      borderRadius: r,
      borderSide: BorderSide(color: Theme.of(context).colorScheme.outline),
    ),
  );
}

/// The forms' big action: Material 3 Expressive's medium button, 56dp.
ButtonStyle authButton(BuildContext context) =>
    FilledButton.styleFrom(minimumSize: const Size.fromHeight(56), textStyle: Theme.of(context).textTheme.titleMedium);

/// chit's mark on a slowly turning cookie shape, its name and what it is.
class _Hero extends StatelessWidget {
  const _Hero({required this.mark});
  final double mark;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final wide = mark > 150;
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        _TurningShape(size: mark),
        SizedBox(height: wide ? 32 : 16),
        Text(
          'chit',
          style: (wide ? theme.textTheme.displayMedium : theme.textTheme.headlineLarge)?.copyWith(
            color: scheme.onPrimaryContainer,
            fontWeight: FontWeight.w600,
          ),
        ),
        const SizedBox(height: 4),
        Text(
          'Notes and lists for the people you live with',
          textAlign: TextAlign.center,
          style: (wide ? theme.textTheme.titleMedium : theme.textTheme.bodyMedium)?.copyWith(
            color: scheme.onPrimaryContainer.withValues(alpha: 0.8),
          ),
        ),
      ],
    );
  }
}

/// The mark on a 12-sided cookie in the primary color, turning once a
/// minute, with a faint soft burst turning the other way behind it. Still
/// when the platform asks for less motion.
class _TurningShape extends StatefulWidget {
  const _TurningShape({required this.size});
  final double size;

  @override
  State<_TurningShape> createState() => _TurningShapeState();
}

class _TurningShapeState extends State<_TurningShape> with SingleTickerProviderStateMixin {
  late final _turn = AnimationController(vsync: this, duration: const Duration(seconds: 60));

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (MediaQuery.disableAnimationsOf(context)) {
      _turn.stop();
    } else if (!_turn.isAnimating) {
      _turn.repeat();
    }
  }

  @override
  void dispose() {
    _turn.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final s = widget.size;
    return SizedBox.square(
      dimension: s * 1.5,
      child: Stack(
        alignment: Alignment.center,
        children: [
          RotationTransition(
            turns: ReverseAnimation(_turn),
            child: DecoratedBox(
              decoration: ShapeDecoration(
                color: scheme.onPrimaryContainer.withValues(alpha: 0.07),
                shape: MaterialShapeBorder(shape: MaterialShapes.softBurst),
              ),
              child: SizedBox.square(dimension: s * 1.5),
            ),
          ),
          RotationTransition(
            turns: _turn,
            child: DecoratedBox(
              decoration: ShapeDecoration(
                color: scheme.primary,
                shape: MaterialShapeBorder(shape: MaterialShapes.cookie12Sided),
              ),
              child: SizedBox.square(dimension: s),
            ),
          ),
          ExcludeSemantics(child: ChitMark(size: s * 0.6, color: scheme.onPrimary)),
        ],
      ),
    );
  }
}
