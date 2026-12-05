/// Drawing strokes and paper onto a canvas, in page units, and rendering a
/// whole drawing to a PNG.
library;

import 'dart:math' as math;
import 'dart:typed_data';
import 'dart:ui' as ui;

import 'package:flutter/painting.dart';
import 'package:perfect_freehand/perfect_freehand.dart';

import 'drawing_file.dart';
import 'model.dart';

const _defaultSurface = Color(0xFFFFFFFF);
const _defaultInk = Color(0xFF1F1F1F);

/// Resolves a stroke's [color] against the active surface's [onSurface] ink.
Color resolveInk(int color, Color onSurface) => color == autoInk ? onSurface : Color(color);

/// Rule/dot color derived from the surface's ink tone: subtle enough to stay
/// behind strokes on light, dark, dynamic, AMOLED, and colored note surfaces.
Color paperRuleColor(Color ink) => ink.withValues(alpha: 0.22);

/// The paper's rule spacing, in page units.
const ruleGap = 40.0;

/// How see-through the highlighter is.
const highlighterAlpha = 0.38;

final _outlines = Expando<Path>();

/// [s]'s ink as a filled outline (perfect_freehand's), made once per
/// stroke. [live] draws the end of a stroke still being drawn a touch
/// behind the pointer, as perfect_freehand smooths it.
Path outlineOf(Stroke s, {bool live = false}) {
  if (!live) return _outlines[s] ??= _outline(s, complete: true);
  return _outline(s, complete: false);
}

Path _outline(Stroke s, {required bool complete}) {
  final options = switch (s.brush) {
    // thins as it speeds up, or with less pressure from a stylus
    Brush.pen => StrokeOptions(
      size: s.size,
      thinning: 0.5,
      smoothing: 0.5,
      streamline: 0.45,
      simulatePressure: !s.pressured,
      isComplete: complete,
    ),
    // even all along, like felt
    Brush.marker => StrokeOptions(
      size: s.size,
      thinning: 0,
      smoothing: 0.5,
      streamline: 0.5,
      simulatePressure: false,
      isComplete: complete,
    ),
    Brush.highlighter => StrokeOptions(
      size: s.size,
      thinning: 0,
      smoothing: 0.6,
      streamline: 0.6,
      simulatePressure: false,
      isComplete: complete,
    ),
  };
  final pts = s.pressured || s.brush == Brush.pen ? s.points : [for (final p in s.points) PointVector(p.x, p.y, 0.5)];
  return _pathOf(getStroke(pts, options: options));
}

/// A closed smooth path through an outline's points: quadratic curves
/// between their midpoints.
Path _pathOf(List<Offset> pts) {
  final path = Path();
  if (pts.isEmpty) return path;
  if (pts.length < 3) {
    return path..addOval(Rect.fromCircle(center: pts.first, radius: 1));
  }
  path.moveTo(pts.first.dx, pts.first.dy);
  for (var i = 1; i < pts.length - 1; i++) {
    final p0 = pts[i], p1 = pts[i + 1];
    path.quadraticBezierTo(p0.dx, p0.dy, (p0.dx + p1.dx) / 2, (p0.dy + p1.dy) / 2);
  }
  return path..close();
}

Paint inkOf(Stroke s, {Color onSurface = _defaultInk}) {
  final c = resolveInk(s.color, onSurface);
  return Paint()
    ..isAntiAlias = true
    ..style = PaintingStyle.fill
    ..color = s.brush == Brush.highlighter ? c.withValues(alpha: highlighterAlpha) : c;
}

void paintStroke(Canvas canvas, Stroke s, {bool live = false, Color onSurface = _defaultInk}) =>
    canvas.drawPath(outlineOf(s, live: live), inkOf(s, onSurface: onSurface));

/// Paints [paper]'s rules (dots, lines, or grid) aligned to [gap] across
/// [area] in page coordinates. Used for bounded export, live previews, and
/// edge-to-edge viewport tiling in the editor.
void paintPaperRules(
  Canvas canvas,
  Rect area,
  Paper paper, {
  required Color ruleColor,
  double gap = ruleGap,
  double lineWidth = 1.5,
  double? dotRadius,
}) {
  if (paper == Paper.plain || area.isEmpty || gap <= 0) return;
  final rule = Paint()
    ..color = ruleColor
    ..strokeWidth = lineWidth
    ..isAntiAlias = true;
  final firstX = (area.left / gap).ceil() * gap;
  final firstY = (area.top / gap).ceil() * gap;
  switch (paper) {
    case Paper.plain:
      break;
    case Paper.dots:
      final r = dotRadius ?? lineWidth * 1.4;
      final dot = Paint()
        ..color = ruleColor
        ..strokeWidth = r * 2
        ..strokeCap = StrokeCap.round
        ..isAntiAlias = true;
      final pts = <Offset>[];
      for (var y = firstY; y < area.bottom; y += gap) {
        for (var x = firstX; x < area.right; x += gap) {
          pts.add(Offset(x, y));
        }
      }
      if (pts.isNotEmpty) canvas.drawPoints(ui.PointMode.points, pts, dot);
    case Paper.lines:
      final startY = math.max(gap * 2, firstY);
      for (var y = startY; y < area.bottom; y += gap) {
        canvas.drawLine(Offset(area.left, y), Offset(area.right, y), rule);
      }
    case Paper.grid:
      for (var y = firstY; y < area.bottom; y += gap) {
        canvas.drawLine(Offset(area.left, y), Offset(area.right, y), rule);
      }
      for (var x = firstX; x < area.right; x += gap) {
        canvas.drawLine(Offset(x, area.top), Offset(x, area.bottom), rule);
      }
  }
}

/// The page: surface (or the photo underneath) across [d]'s width and
/// height, then its rules. Pass a null [background] to paint rules onto an
/// already-colored surface without covering it.
void paintPaper(
  Canvas canvas,
  Drawing d, {
  ui.Image? photo,
  Color? background = _defaultSurface,
  Color? ruleColor,
  Color onSurface = _defaultInk,
  double lineWidth = 1.5,
}) {
  final page = Offset.zero & Size(d.width, d.height);
  if (background != null) canvas.drawRect(page, Paint()..color = background);
  if (photo != null) {
    paintImage(canvas: canvas, rect: page, image: photo, fit: BoxFit.cover, filterQuality: FilterQuality.medium);
    return;
  }
  paintPaperRules(canvas, page, d.paper, ruleColor: ruleColor ?? paperRuleColor(onSurface), lineWidth: lineWidth);
}

/// Every stroke but [skip], in order.
void paintStrokes(
  Canvas canvas,
  Iterable<Stroke> strokes, {
  Set<int> skip = const {},
  Color onSurface = _defaultInk,
}) {
  for (final s in strokes) {
    if (!skip.contains(s.id)) paintStroke(canvas, s, onSurface: onSurface);
  }
}

/// The scale a drawing is rendered at: twice its units across (2000 px),
/// less for a tall page so its long side stays within 4096 px.
double exportScale(Drawing d) => math.min(2.0, 4096 / math.max(d.width, d.height));

/// [d] as a PNG with its strokes (and [photoBytes], the photo under them)
/// inside, ready to attach.
Future<Uint8List> exportDrawing(
  Drawing d, {
  ui.Image? photo,
  Uint8List? photoBytes,
  Color background = _defaultSurface,
  Color onSurface = _defaultInk,
  Color? ruleColor,
}) async {
  final scale = exportScale(d);
  final w = (d.width * scale).round(), h = (d.height * scale).round();
  final rec = ui.PictureRecorder();
  final canvas = Canvas(rec)..scale(scale);
  paintPaper(canvas, d, photo: photo, background: background, ruleColor: ruleColor, onSurface: onSurface);
  paintStrokes(canvas, d.strokes, onSurface: onSurface);
  final image = await rec.endRecording().toImage(w, h);
  try {
    final data = await image.toByteData(format: ui.ImageByteFormat.png);
    if (data == null) throw StateError('the drawing could not be rendered');
    return packDrawing(data.buffer.asUint8List(), d, photo: photoBytes);
  } finally {
    image.dispose();
  }
}

/// [bytes] decoded as a picture, no larger than [maxSide] on its long side
/// (a phone photo is far bigger than a page needs). Uses
/// [ui.instantiateImageCodecWithSize] rather than `ImageDescriptor.width`
/// because the web engine does not support reading dimensions from an
/// encoded `ImageDescriptor`.
Future<ui.Image> decodePicture(Uint8List bytes, {int maxSide = 2048}) async {
  final buffer = await ui.ImmutableBuffer.fromUint8List(bytes);
  final codec = await ui.instantiateImageCodecWithSize(
    buffer,
    getTargetSize: (w, h) {
      final long = math.max(w, h);
      if (long <= maxSide) return const ui.TargetImageSize();
      final shrink = maxSide / long;
      return ui.TargetImageSize(
        width: math.max(1, (w * shrink).round()),
        height: math.max(1, (h * shrink).round()),
      );
    },
  );
  try {
    final frame = await codec.getNextFrame();
    return frame.image;
  } finally {
    codec.dispose();
  }
}
