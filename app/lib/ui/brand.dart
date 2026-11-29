import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';

/// chit's mark, two-tone: the body in a color from the scheme, the face
/// fixed (dark eyes with white catchlights, a dark mouth), so it reads the
/// same on any background. Three cuts of the same drawing, each for the
/// sizes it survives at: the full face from 64dp, the icon cut (no cheeks,
/// second catchlight or tongue) from 32dp, and the tiny cut (eye dots and
/// smile) below that. tool/brand.py writes them from the masters.
class ChitMark extends StatelessWidget {
  const ChitMark({super.key, required this.size, this.color, this.semanticLabel = 'chit'});

  final double size;

  /// The body's color. Defaults to the scheme's primary, the bare mark on
  /// a page.
  final Color? color;
  final String? semanticLabel;

  static String _asset(double size) => switch (size) {
    >= 64 => 'assets/brand/chit-full-face.svg',
    >= 32 => 'assets/brand/chit-icon-face.svg',
    _ => 'assets/brand/chit-tiny-face.svg',
  };

  @override
  Widget build(BuildContext context) => SvgPicture.asset(
    _asset(size),
    width: size,
    height: size,
    semanticsLabel: semanticLabel,
    excludeFromSemantics: semanticLabel == null,
    theme: SvgTheme(currentColor: color ?? Theme.of(context).colorScheme.primary),
  );
}
