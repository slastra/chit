part of 'editor.dart';

/// The surface (or photo) and everything finished on it. Finished strokes are
/// recorded into a cached Picture once per change; the surface and dot grid
/// tile cleanly across the entire viewport so desktop windows fill edge-to-edge.
class _PagePainter extends CustomPainter {
  _PagePainter(this.s, {required this.scheme}) : super(repaint: s._viewTick);
  final DrawingEditorState s;
  final ColorScheme scheme;

  ui.Picture _strokesPicture(Drawing d) {
    final inkKey = scheme.onSurface.toARGB32();
    if (s._picture case final p? when s._pictureVersion == s._version && s._pictureInk == inkKey) {
      return p;
    }
    s._picture?.dispose();
    final rec = ui.PictureRecorder();
    final canvas = Canvas(rec);
    if (s._photo case final photo?) {
      paintPaper(canvas, d, photo: photo, background: scheme.surface);
    }
    paintStrokes(
      canvas,
      d.strokes,
      skip: {...s._erasing, ...s._selected},
      onSurface: scheme.onSurface,
    );
    s._pictureVersion = s._version;
    s._pictureInk = inkKey;
    return s._picture = rec.endRecording();
  }

  @override
  void paint(Canvas canvas, Size size) {
    final d = s._d;
    if (d == null) return;
    final page = s._pan & Size(d.width * s._zoom, d.height * s._zoom);

    if (s._photo != null) {
      final rrect = RRect.fromRectAndRadius(page, const Radius.circular(12));
      canvas.drawShadow(Path()..addRRect(rrect), scheme.shadow, 4, false);
      canvas
        ..save()
        ..clipRRect(rrect)
        ..translate(s._pan.dx, s._pan.dy)
        ..scale(s._zoom)
        ..drawPicture(_strokesPicture(d))
        ..restore();
      return;
    }

    // Blank/surface drawing: full-bleed surface + seamless edge-to-edge rules
    // across the entire viewport in page-aligned coordinates.
    canvas.drawRect(Offset.zero & size, Paint()..color = scheme.surface);
    final visible = Rect.fromLTWH(-s._pan.dx / s._zoom, -s._pan.dy / s._zoom, size.width / s._zoom, size.height / s._zoom);
    var gap = ruleGap;
    while (gap * s._zoom < 12) {
      gap *= 2;
    }
    final screenDot = (1.55 * math.sqrt(s._zoom)).clamp(1.15, 2.5);
    canvas
      ..save()
      ..translate(s._pan.dx, s._pan.dy)
      ..scale(s._zoom);
    paintPaperRules(
      canvas,
      visible,
      d.paper,
      ruleColor: paperRuleColor(scheme.onSurface),
      gap: gap,
      lineWidth: (1.1 / s._zoom).clamp(0.7, 2.0),
      dotRadius: screenDot / s._zoom,
    );
    canvas
      ..drawPicture(_strokesPicture(d))
      ..restore();

    // Hint the saved page boundary whenever out-of-page area is visible (e.g.
    // zoomed out, or a widescreen desktop drawing opened on a tall phone).
    final showsMargin = page.top > 1 || page.left > 1 || page.right < size.width - 1;
    if (showsMargin || (!s._fitted && s._zoom < s._fitZoom * 0.92)) {
      final guide = Paint()
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1
        ..color = scheme.outlineVariant.withValues(alpha: 0.55);
      _OverlayPainter._dashed(canvas, page, guide);
    }
  }

  @override
  bool shouldRepaint(_PagePainter old) => old.scheme != scheme;
}

/// What moves with the pointer: the stroke being drawn, the lasso's loop,
/// and the selection with its box and resize handle.
class _OverlayPainter extends CustomPainter {
  _OverlayPainter(this.s, {required this.scheme, required this.accent})
    : super(repaint: Listenable.merge([s._inkTick, s._viewTick]));
  final DrawingEditorState s;
  final ColorScheme scheme;
  final Color accent;

  @override
  void paint(Canvas canvas, Size size) {
    final d = s._d;
    if (d == null) return;
    final page = s._pan & Size(d.width * s._zoom, d.height * s._zoom);
    canvas.save();
    if (s._photo != null) {
      canvas.clipRRect(RRect.fromRectAndRadius(page, const Radius.circular(12)));
    }
    canvas
      ..translate(s._pan.dx, s._pan.dy)
      ..scale(s._zoom);
    if (s._selected.isNotEmpty) {
      canvas
        ..save()
        ..translate(s._selShift.dx, s._selShift.dy)
        ..scale(s._selScale);
      for (final st in d.strokes) {
        if (s._selected.contains(st.id)) {
          paintStroke(canvas, st, onSurface: scheme.onSurface);
        }
      }
      canvas.restore();
    }
    if (s._live case final pts?) {
      final setting = _setting[s._liveBrush]!;
      paintStroke(
        canvas,
        Stroke(id: -1, brush: s._liveBrush, color: s._activeColor(s._liveBrush), size: setting.size, points: pts),
        live: true,
        onSurface: scheme.onSurface,
      );
    }
    if (s._loop case final loop? when loop.length > 1) {
      final path = Path()..addPolygon(loop, false);
      canvas.drawPath(
        path,
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = 2 / s._zoom
          ..color = accent,
      );
    }
    canvas.restore();

    if (s._selected.isNotEmpty) {
      final box = s._selScreen;
      final line = Paint()
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1.5
        ..color = accent;
      _dashed(canvas, box, line);
      canvas
        ..drawCircle(box.bottomRight, 9, Paint()..color = accent)
        ..drawCircle(box.bottomRight, 4, Paint()..color = scheme.surface);
    }
  }

  static void _dashed(Canvas canvas, Rect r, Paint p) {
    const dash = 6.0, gap = 4.0;
    void line(Offset a, Offset b) {
      final len = (b - a).distance;
      final dir = (b - a) / len;
      for (var t = 0.0; t < len; t += dash + gap) {
        canvas.drawLine(a + dir * t, a + dir * math.min(t + dash, len), p);
      }
    }

    line(r.topLeft, r.topRight);
    line(r.topRight, r.bottomRight);
    line(r.bottomRight, r.bottomLeft);
    line(r.bottomLeft, r.topLeft);
  }

  @override
  bool shouldRepaint(_OverlayPainter old) => true;
}
