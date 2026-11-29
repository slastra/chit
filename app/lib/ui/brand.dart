import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';

/// chit's mark in full color, the app icon's swirl without its tile. Three
/// cuts of the same drawing, each for the sizes it survives at: the full
/// face from 64dp, the icon cut (no cheeks, second catchlight or tongue)
/// from 32dp, and the tiny cut (eye dots and smile) below that.
/// tool/brand.py writes them from the masters.
class ChitMark extends StatelessWidget {
  const ChitMark({super.key, required this.size, this.semanticLabel = 'chit'});

  final double size;

  final String? semanticLabel;

  static String _asset(double size) => switch (size) {
    >= 64 => 'assets/brand/chit-full-color.svg',
    >= 32 => 'assets/brand/chit-icon-color.svg',
    _ => 'assets/brand/chit-tiny-color.svg',
  };

  @override
  Widget build(BuildContext context) => SvgPicture.asset(
    _asset(size),
    width: size,
    height: size,
    semanticsLabel: semanticLabel,
    excludeFromSemantics: semanticLabel == null,
  );
}
