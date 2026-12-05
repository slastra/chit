/// A drawing as strokes: what the editor changes and what a saved drawing
/// carries inside its PNG, so it opens again as strokes rather than pixels.
library;

import 'dart:math' as math;
import 'dart:ui';

import 'package:perfect_freehand/perfect_freehand.dart';

/// A drawing's width in its own units, whatever the screen: a stroke saved
/// on a phone lands in the same place on a desktop.
const pageWidth = 1000.0;

/// Sentinel stroke color meaning "follow the active surface's ink"
/// (`onSurface` or `onPrimaryContainer`), so neutral strokes adapt cleanly
/// across light, dark, dynamic, and colored note surfaces.
const autoInk = 0;

/// The brushes. Each draws with its own feel: the pen thins with speed or
/// a stylus's pressure, the marker is even, the highlighter wide and see
/// through.
enum Brush {
  pen,
  marker,
  highlighter;

  static Brush named(String? name) => values.firstWhere((b) => b.name == name, orElse: () => pen);
}

/// What the page looks like under the strokes.
enum Paper {
  plain('Plain'),
  dots('Dots'),
  lines('Lines'),
  grid('Grid');

  const Paper(this.label);
  final String label;

  static Paper named(String? name) => values.firstWhere((p) => p.name == name, orElse: () => dots);
}

/// One stroke: the points as drawn, in page units, with a stylus's
/// pressure when there was one (null otherwise: the pen then thins with
/// speed). Never changed in place: moving one makes a new stroke.
final class Stroke {
  Stroke({required this.id, required this.brush, required this.color, required this.size, required this.points});

  final int id;
  final Brush brush;

  /// Opaque ARGB, or [autoInk] (`0`) to adopt the surface's ink. The
  /// highlighter's transparency is its own.
  final int color;

  /// Width across, in page units.
  final double size;
  final List<PointVector> points;

  bool get pressured => points.isNotEmpty && points.first.pressure != null;

  /// Where the ink falls, its width included.
  late final Rect bounds = () {
    if (points.isEmpty) return Rect.zero;
    var l = points.first.x, t = points.first.y, r = l, b = t;
    for (final p in points) {
      l = math.min(l, p.x);
      t = math.min(t, p.y);
      r = math.max(r, p.x);
      b = math.max(b, p.y);
    }
    return Rect.fromLTRB(l, t, r, b).inflate(size / 2);
  }();

  Stroke copy({int? id, double scale = 1, Offset shift = Offset.zero}) => Stroke(
    id: id ?? this.id,
    brush: brush,
    color: color,
    size: size * scale,
    points: [for (final p in points) PointVector(p.x * scale + shift.dx, p.y * scale + shift.dy, p.pressure)],
  );

  /// Coordinates to a tenth of a unit, pressure to a hundredth: plenty for
  /// ink, and a third the size of full doubles.
  Map<String, Object?> toJson() => {
    'id': id,
    'brush': brush.name,
    'color': color,
    'size': _round(size, 10),
    if (pressured) 'pressure': true,
    'points': [
      for (final p in points) ...[_round(p.x, 10), _round(p.y, 10), if (pressured) _round(p.pressure ?? 0.5, 100)],
    ],
  };

  static Stroke fromJson(Map<String, Object?> j) {
    final pressured = j['pressure'] == true;
    final flat = [for (final n in (j['points'] as List?) ?? const []) (n as num).toDouble()];
    final step = pressured ? 3 : 2;
    return Stroke(
      id: (j['id'] as num?)?.toInt() ?? 0,
      brush: Brush.named(j['brush'] as String?),
      color: (j['color'] as num?)?.toInt() ?? autoInk,
      size: (j['size'] as num?)?.toDouble() ?? 4,
      points: [
        for (var i = 0; i + step <= flat.length; i += step)
          PointVector(flat[i], flat[i + 1], pressured ? flat[i + 2] : null),
      ],
    );
  }
}

num _round(double v, int by) {
  final r = (v * by).round() / by;
  return r == r.roundToDouble() ? r.toInt() : r;
}

/// The page and its strokes, in drawing order.
final class Drawing {
  Drawing({this.width = pageWidth, required this.height, this.paper = Paper.dots, List<Stroke>? strokes})
    : strokes = strokes ?? [];

  final double width;
  double height;
  Paper paper;
  final List<Stroke> strokes;

  bool get isEmpty => strokes.isEmpty;

  int get nextId => strokes.fold(0, (m, s) => math.max(m, s.id)) + 1;

  Map<String, Object?> toJson() => {
    'v': 2,
    'width': _round(width, 10),
    'height': _round(height, 10),
    'paper': paper.name,
    'strokes': [for (final s in strokes) s.toJson()],
  };

  static Drawing fromJson(Map<String, Object?> j) => Drawing(
    width: (j['width'] as num?)?.toDouble() ?? pageWidth,
    height: (j['height'] as num?)?.toDouble() ?? pageWidth,
    paper: Paper.named(j['paper'] as String?),
    strokes: [for (final s in (j['strokes'] as List?) ?? const []) Stroke.fromJson((s as Map).cast())],
  );

  // ---- finding strokes ---------------------------------------------------

  /// The strokes an eraser [radius] across at [at] touches.
  List<Stroke> touching(Offset at, double radius) => [
    for (final s in strokes)
      if (s.bounds.inflate(radius).contains(at) && _near(s, at, radius + s.size / 2)) s,
  ];

  static bool _near(Stroke s, Offset at, double reach) {
    final pts = s.points;
    if (pts.length == 1) return (pts.first - at).distance <= reach;
    for (var i = 1; i < pts.length; i++) {
      if (_toSegment(at, pts[i - 1], pts[i]) <= reach) return true;
    }
    return false;
  }

  static double _toSegment(Offset p, Offset a, Offset b) {
    final ab = b - a;
    final len2 = ab.dx * ab.dx + ab.dy * ab.dy;
    if (len2 == 0) return (p - a).distance;
    final t = (((p.dx - a.dx) * ab.dx + (p.dy - a.dy) * ab.dy) / len2).clamp(0.0, 1.0);
    return (p - (a + ab * t)).distance;
  }

  /// The strokes a lasso [loop] takes: those with most of their points
  /// inside it.
  List<Stroke> inside(List<Offset> loop) {
    if (loop.length < 3) return const [];
    final box = _boundsOf(loop);
    return [
      for (final s in strokes)
        if (box.overlaps(s.bounds) && _share(s, loop) > 0.5) s,
    ];
  }

  static double _share(Stroke s, List<Offset> loop) {
    // a long stroke is judged on a sample of its points
    final step = math.max(1, s.points.length ~/ 64);
    var inside = 0, all = 0;
    for (var i = 0; i < s.points.length; i += step) {
      all++;
      if (contains(loop, s.points[i])) inside++;
    }
    return all == 0 ? 0 : inside / all;
  }

  /// Whether [p] is inside the polygon [loop] (even-odd).
  static bool contains(List<Offset> loop, Offset p) {
    var inside = false;
    for (var i = 0, j = loop.length - 1; i < loop.length; j = i++) {
      final a = loop[i], b = loop[j];
      if ((a.dy > p.dy) != (b.dy > p.dy) && p.dx < (b.dx - a.dx) * (p.dy - a.dy) / (b.dy - a.dy) + a.dx) {
        inside = !inside;
      }
    }
    return inside;
  }

  static Rect _boundsOf(List<Offset> pts) {
    var l = pts.first.dx, t = pts.first.dy, r = l, b = t;
    for (final p in pts) {
      l = math.min(l, p.dx);
      t = math.min(t, p.dy);
      r = math.max(r, p.dx);
      b = math.max(b, p.dy);
    }
    return Rect.fromLTRB(l, t, r, b);
  }
}

/// Where a group of strokes falls.
Rect boundsOf(Iterable<Stroke> strokes) =>
    strokes.isEmpty ? Rect.zero : strokes.map((s) => s.bounds).reduce((a, b) => a.expandToInclude(b));

// ---- history -----------------------------------------------------------------

/// One change to a drawing, undoable.
sealed class Edit {
  const Edit();
  void apply(Drawing d);
  void revert(Drawing d);
}

/// Strokes added on top.
final class Added extends Edit {
  const Added(this.strokes);
  final List<Stroke> strokes;

  @override
  void apply(Drawing d) => d.strokes.addAll(strokes);

  @override
  void revert(Drawing d) {
    final ids = {for (final s in strokes) s.id};
    d.strokes.removeWhere((s) => ids.contains(s.id));
  }
}

/// Strokes taken away (erased, deleted, or the page cleared), put back
/// where they were in the drawing order on undo.
final class Removed extends Edit {
  Removed(List<Stroke> strokes, Drawing from)
    : _at = [for (final s in strokes) (index: from.strokes.indexWhere((x) => x.id == s.id), stroke: s)]
        ..sort((a, b) => a.index.compareTo(b.index));

  final List<({int index, Stroke stroke})> _at;

  @override
  void apply(Drawing d) {
    final ids = {for (final e in _at) e.stroke.id};
    d.strokes.removeWhere((s) => ids.contains(s.id));
  }

  @override
  void revert(Drawing d) {
    for (final e in _at) {
      d.strokes.insert(e.index.clamp(0, d.strokes.length), e.stroke);
    }
  }
}

/// Strokes swapped for new versions of themselves (moved or resized),
/// each keeping its place in the drawing order.
final class Replaced extends Edit {
  const Replaced(this.before, this.after);
  final List<Stroke> before, after;

  static void _swap(Drawing d, List<Stroke> to) {
    final by = {for (final s in to) s.id: s};
    for (var i = 0; i < d.strokes.length; i++) {
      if (by[d.strokes[i].id] case final s?) d.strokes[i] = s;
    }
  }

  @override
  void apply(Drawing d) => _swap(d, after);

  @override
  void revert(Drawing d) => _swap(d, before);
}

final class PaperChanged extends Edit {
  const PaperChanged(this.before, this.after);
  final Paper before, after;

  @override
  void apply(Drawing d) => d.paper = after;

  @override
  void revert(Drawing d) => d.paper = before;
}

/// What was done to a drawing, to undo and redo.
final class History {
  final _done = <Edit>[];
  final _undone = <Edit>[];

  bool get canUndo => _done.isNotEmpty;
  bool get canRedo => _undone.isNotEmpty;

  /// Whether anything has changed since the drawing opened (undoing it all
  /// counts as nothing).
  bool get changed => _done.isNotEmpty;

  void record(Drawing d, Edit c) {
    c.apply(d);
    _done.add(c);
    _undone.clear();
  }

  bool undo(Drawing d) {
    if (_done.isEmpty) return false;
    final c = _done.removeLast()..revert(d);
    _undone.add(c);
    return true;
  }

  bool redo(Drawing d) {
    if (_undone.isEmpty) return false;
    final c = _undone.removeLast()..apply(d);
    _done.add(c);
    return true;
  }
}
