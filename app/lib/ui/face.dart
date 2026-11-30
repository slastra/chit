import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

/// A person's face: a small face (the mark's eyes, catchlights and cheeks)
/// on one of Material's expressive shapes, its fill, shape, turn and
/// features all drawn from their id, so the same person looks the same on
/// every device with nothing to upload or fetch.
class Face extends StatelessWidget {
  const Face({super.key, required this.id, required this.size});
  final String id;
  final double size;

  @override
  Widget build(BuildContext context) => RepaintBoundary(
    child: CustomPaint(size: Size.square(size), painter: _FacePainter(_FaceSpec.of(id))),
  );
}

enum _Eye { dot, big, tall, happy, sleepy }

enum _Mouth { smile, grin, cat, o, tongue }

/// What a face is made of, decided once per id.
@immutable
class _FaceSpec {
  const _FaceSpec._(this.fill, this.shape, this.turn, this.eye, this.wink, this.mouth, this.cheeks);

  final Color fill;
  final int shape;

  /// Radians.
  final double turn;
  final _Eye eye;
  final bool wink;
  final _Mouth mouth;
  final bool cheeks;

  static final _cache = <String, _FaceSpec>{};

  factory _FaceSpec.of(String id) => _cache.putIfAbsent(id, () {
    final r = _Rng(id);
    T pick<T>(List<T> a) => a[(r.next() * a.length).floor()];
    return _FaceSpec._(
      pick(_fills),
      (r.next() * _shapes.length).floor(),
      (r.next() * 8).floor() * math.pi / 16,
      pick(const [_Eye.dot, _Eye.dot, _Eye.big, _Eye.tall, _Eye.happy, _Eye.sleepy]),
      r.next() < .12,
      pick(const [_Mouth.smile, _Mouth.smile, _Mouth.grin, _Mouth.cat, _Mouth.o, _Mouth.tongue]),
      r.next() < .7,
    );
  });

  @override
  bool operator ==(Object other) =>
      other is _FaceSpec &&
      other.fill == fill &&
      other.shape == shape &&
      other.turn == turn &&
      other.eye == eye &&
      other.wink == wink &&
      other.mouth == mouth &&
      other.cheeks == cheeks;

  @override
  int get hashCode => Object.hash(fill, shape, turn, eye, wink, mouth, cheeks);
}

/// Pastels that hold up on light and dark surfaces alike.
const _fills = [
  Color(0xffffc9a8),
  Color(0xffffe09a),
  Color(0xffcdeaa6),
  Color(0xffa8e3d0),
  Color(0xffa9d4f5),
  Color(0xffc4c1f7),
  Color(0xffefc0e6),
  Color(0xffffb3b3),
  Color(0xfff5d3a1),
  Color(0xffb9e6f0),
  Color(0xffd9c8a8),
  Color(0xffc8e0b4),
];
const _ink = Color(0xff21170f);
const _cheek = Color(0xbff58e9e); // 75%
const _tongue = Color(0xfff27d8f);

/// A seeded stream of choices: xorshift32 from the id's FNV-1a hash, kept
/// to 32 bits by hand so the web build picks the same as the others.
class _Rng {
  _Rng(String seed) : _x = fnv1a(seed) == 0 ? 1 : fnv1a(seed);
  int _x;

  double next() {
    var x = _x;
    x ^= (x << 13) & 0xffffffff;
    x ^= x >> 17;
    x ^= (x << 5) & 0xffffffff;
    _x = x;
    return x / 4294967296;
  }
}

/// FNV-1a over UTF-16 code units, 32 bits. The multiply by 0x01000193 is
/// split (2^24 + 0x193) so it stays exact where ints are doubles.
int fnv1a(String s) {
  var h = 0x811c9dc5;
  for (final c in s.codeUnits) {
    h ^= c;
    h = (((h & 0xff) << 24) + h * 0x193) & 0xffffffff;
  }
  return h;
}

/// Material's expressive shapes as polar curves in a 100-unit box, radius
/// against angle.
final List<double Function(double t)> _shapes = [
  (t) => 44, // circle
  (t) => 41 + 4.5 * math.cos(4 * t + math.pi / 4), // cookie, 4 sides
  (t) => 42 + 3 * math.cos(6 * t), // cookie, 6
  (t) => 43 + 2.4 * math.cos(9 * t), // cookie, 9
  (t) => 38 + 7.5 * math.pow(math.cos(2 * t + math.pi / 4).abs(), .8), // clover
  (t) => 43 + 2.2 * math.cos(8 * t), // sunny
  (t) => 42 + 3.6 * math.cos(12 * t), // soft burst
  (t) => 44 / math.pow(math.pow(math.cos(t).abs(), 4) + math.pow(math.sin(t).abs(), 4), .25) * .93, // squircle
];

final _paths = List<Path?>.filled(_shapes.length, null);

Path _shapePath(int i) => _paths[i] ??= () {
  const steps = 144;
  final fn = _shapes[i];
  final p = Path();
  for (var k = 0; k <= steps; k++) {
    final t = k / steps * 2 * math.pi;
    final r = fn(t);
    final x = 50 + r * math.cos(t), y = 50 + r * math.sin(t);
    k == 0 ? p.moveTo(x, y) : p.lineTo(x, y);
  }
  return p..close();
}();

class _FacePainter extends CustomPainter {
  _FacePainter(this.f);
  final _FaceSpec f;

  static const _s = 1.32; // the features' scale
  static const _cx = 50.0, _cy = 53.0, _spread = 12.0;

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 100, size.height / 100);
    canvas
      ..save()
      ..translate(50, 50)
      ..rotate(f.turn)
      ..translate(-50, -50)
      ..drawPath(_shapePath(f.shape), Paint()..color = f.fill)
      ..restore();

    const ey = _cy - 3 * _s;
    _eye(canvas, f.eye, _cx - _spread * _s, ey);
    _eye(canvas, f.wink ? _Eye.happy : f.eye, _cx + _spread * _s, ey);
    if (f.cheeks) {
      final cheek = Paint()..color = _cheek;
      for (final dx in const [-1, 1]) {
        canvas.drawOval(
          Rect.fromCenter(
            center: Offset(_cx + dx * (_spread + 5) * _s, _cy + 5 * _s),
            width: 9.2 * _s,
            height: 5.2 * _s,
          ),
          cheek,
        );
      }
    }
    _mouth(canvas, f.mouth, _cx, _cy + 6 * _s);
    canvas.restore();
  }

  static final _fillInk = Paint()..color = _ink;
  static final _white = Paint()..color = const Color(0xffffffff);
  static Paint _stroke(double w) => Paint()
    ..color = _ink
    ..style = PaintingStyle.stroke
    ..strokeWidth = w * _s
    ..strokeCap = StrokeCap.round
    ..strokeJoin = StrokeJoin.round;

  static void _eye(Canvas c, _Eye kind, double x, double y) {
    const s = _s;
    switch (kind) {
      case _Eye.dot:
        c
          ..drawCircle(Offset(x, y), 5 * s, _fillInk)
          ..drawCircle(Offset(x - 1.6 * s, y - 1.7 * s), 1.7 * s, _white);
      case _Eye.big:
        c
          ..drawCircle(Offset(x, y), 6.6 * s, _fillInk)
          ..drawCircle(Offset(x - 2.2 * s, y - 2.3 * s), 2.3 * s, _white)
          ..drawCircle(Offset(x + 2.2 * s, y + 2 * s), 1 * s, _white);
      case _Eye.tall:
        c
          ..drawOval(Rect.fromCenter(center: Offset(x, y), width: 7.6 * s, height: 11.6 * s), _fillInk)
          ..drawCircle(Offset(x - 1.2 * s, y - 2.4 * s), 1.4 * s, _white);
      case _Eye.happy:
        c.drawPath(
          Path()
            ..moveTo(x - 5 * s, y + 2 * s)
            ..quadraticBezierTo(x, y - 6 * s, x + 5 * s, y + 2 * s),
          _stroke(2.6),
        );
      case _Eye.sleepy:
        c.drawPath(
          Path()
            ..moveTo(x - 5 * s, y - 1 * s)
            ..quadraticBezierTo(x, y + 5 * s, x + 5 * s, y - 1 * s),
          _stroke(2.6),
        );
    }
  }

  static void _mouth(Canvas c, _Mouth kind, double x, double y) {
    const s = _s;
    switch (kind) {
      case _Mouth.smile:
        c.drawPath(
          Path()
            ..moveTo(x - 5 * s, y)
            ..quadraticBezierTo(x, y + 5.5 * s, x + 5 * s, y),
          _stroke(2.4),
        );
      case _Mouth.grin:
        c
          ..drawPath(
            Path()
              ..moveTo(x - 6.5 * s, y - 1 * s)
              ..quadraticBezierTo(x, y - 2 * s, x + 6.5 * s, y - 1 * s)
              ..quadraticBezierTo(x + 5 * s, y + 8 * s, x, y + 8 * s)
              ..quadraticBezierTo(x - 5 * s, y + 8 * s, x - 6.5 * s, y - 1 * s)
              ..close(),
            _fillInk,
          )
          ..drawPath(
            Path()
              ..moveTo(x - 3 * s, y + 6.4 * s)
              ..quadraticBezierTo(x, y + 2.6 * s, x + 3 * s, y + 6.4 * s)
              ..quadraticBezierTo(x, y + 8 * s, x - 3 * s, y + 6.4 * s)
              ..close(),
            Paint()..color = _tongue,
          );
      case _Mouth.cat:
        c.drawPath(
          Path()
            ..moveTo(x - 6 * s, y)
            ..quadraticBezierTo(x - 3 * s, y + 4.5 * s, x, y)
            ..quadraticBezierTo(x + 3 * s, y + 4.5 * s, x + 6 * s, y),
          _stroke(2.4),
        );
      case _Mouth.o:
        c.drawOval(Rect.fromCenter(center: Offset(x, y + 2 * s), width: 5.6 * s, height: 6.8 * s), _fillInk);
      case _Mouth.tongue:
        c
          ..drawPath(
            Path()
              ..moveTo(x - 5 * s, y)
              ..quadraticBezierTo(x, y + 4 * s, x + 5 * s, y),
            _stroke(2.4),
          )
          ..drawPath(
            Path()
              ..moveTo(x + 0.5 * s, y + 1.8 * s)
              ..quadraticBezierTo(x + 0.9 * s, y + 6.8 * s, x + 3.9 * s, y + 5.8 * s)
              ..quadraticBezierTo(x + 5.9 * s, y + 4.8 * s, x + 4.5 * s, y + 1.0 * s)
              ..close(),
            Paint()..color = _tongue,
          );
    }
  }

  @override
  bool shouldRepaint(_FacePainter old) => old.f != f;
}
