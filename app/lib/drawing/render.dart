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

/// The paper itself: white whatever the theme, as paper is.
const paperColor = Color(0xFFFFFFFF);
const _ruleColor = Color(0xFFD6D8DE);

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

Paint inkOf(Stroke s) {
  final c = Color(s.color);
  return Paint()
    ..isAntiAlias = true
    ..style = PaintingStyle.fill
    ..color = s.brush == Brush.highlighter ? c.withValues(alpha: highlighterAlpha) : c;
}

void paintStroke(Canvas canvas, Stroke s, {bool live = false}) => canvas.drawPath(outlineOf(s, live: live), inkOf(s));

/// The page: paper (or the photo underneath) across [d]'s width and
/// height, then its rules.
void paintPaper(Canvas canvas, Drawing d, {ui.Image? photo, double lineWidth = 1.5}) {
  final page = Offset.zero & Size(d.width, d.height);
  canvas.drawRect(page, Paint()..color = paperColor);
  if (photo != null) {
    paintImage(canvas: canvas, rect: page, image: photo, fit: BoxFit.cover, filterQuality: FilterQuality.medium);
    return;
  }
  final rule = Paint()
    ..color = _ruleColor
    ..strokeWidth = lineWidth;
  switch (d.paper) {
    case Paper.plain:
      break;
    case Paper.dots:
      final dot = Paint()..color = _ruleColor;
      for (var y = ruleGap; y < d.height; y += ruleGap) {
        for (var x = ruleGap; x < d.width; x += ruleGap) {
          canvas.drawCircle(Offset(x, y), lineWidth * 1.4, dot);
        }
      }
    case Paper.lines:
      for (var y = ruleGap * 2; y < d.height; y += ruleGap) {
        canvas.drawLine(Offset(0, y), Offset(d.width, y), rule);
      }
    case Paper.grid:
      for (var y = ruleGap; y < d.height; y += ruleGap) {
        canvas.drawLine(Offset(0, y), Offset(d.width, y), rule);
      }
      for (var x = ruleGap; x < d.width; x += ruleGap) {
        canvas.drawLine(Offset(x, 0), Offset(x, d.height), rule);
      }
  }
}

/// Every stroke but [skip], in order.
void paintStrokes(Canvas canvas, Iterable<Stroke> strokes, {Set<int> skip = const {}}) {
  for (final s in strokes) {
    if (!skip.contains(s.id)) paintStroke(canvas, s);
  }
}

/// The scale a drawing is rendered at: twice its units across (2000 px),
/// less for a tall page so its long side stays within 4096 px.
double exportScale(Drawing d) => math.min(2.0, 4096 / math.max(d.width, d.height));

/// [d] as a PNG with its strokes (and [photoBytes], the photo under them)
/// inside, ready to attach.
Future<Uint8List> exportDrawing(Drawing d, {ui.Image? photo, Uint8List? photoBytes}) async {
  final scale = exportScale(d);
  final w = (d.width * scale).round(), h = (d.height * scale).round();
  final rec = ui.PictureRecorder();
  final canvas = Canvas(rec)..scale(scale);
  paintPaper(canvas, d, photo: photo);
  paintStrokes(canvas, d.strokes);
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
/// (a phone photo is far bigger than a page needs).
Future<ui.Image> decodePicture(Uint8List bytes, {int maxSide = 2048}) async {
  final buffer = await ui.ImmutableBuffer.fromUint8List(bytes);
  final desc = await ui.ImageDescriptor.encoded(buffer);
  final long = math.max(desc.width, desc.height);
  final shrink = long > maxSide ? maxSide / long : 1.0;
  final codec = await desc.instantiateCodec(
    targetWidth: (desc.width * shrink).round(),
    targetHeight: (desc.height * shrink).round(),
  );
  final frame = await codec.getNextFrame();
  codec.dispose();
  desc.dispose();
  buffer.dispose();
  return frame.image;
}
