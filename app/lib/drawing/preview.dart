/// Live vector rendering of surface drawings so note cards, colored notes,
/// the note page, and the viewer all adopt their own surface color and ink
/// immediately instead of showing a flat pre-baked bitmap.
library;

import 'dart:math' as math;
import 'dart:typed_data';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:http/http.dart' as http;
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../data/local_files.dart' as files;
import '../data/media.dart';
import '../state/providers.dart';
import 'drawing_file.dart';
import 'model.dart';
import 'render.dart';

typedef _Unpacked = ({Drawing? drawing, bool hasPhoto});

/// Attachments are immutable (an edit makes a new attachment), so unpacked
/// drawings stay cached in memory for instant scrolling and hero flights.
final _cache = <String, _Unpacked>{};
final _inFlight = <String, Future<_Unpacked>>{};
const _maxCached = 128;

@visibleForTesting
void clearDrawingPreviewCache() {
  _cache.clear();
  _inFlight.clear();
}

Future<_Unpacked> _loadDrawing(Media media, Attachment a) {
  if (_cache[a.id] case final hit?) return Future.value(hit);
  return _inFlight[a.id] ??= _fetch(media, a)
      .then((res) {
        if (res.drawing != null) {
          if (_cache.length >= _maxCached) _cache.remove(_cache.keys.first);
          _cache[a.id] = res;
        }
        return res;
      })
      .whenComplete(() => _inFlight.remove(a.id));
}

Future<_Unpacked> _fetch(Media media, Attachment a) async {
  try {
    Uint8List? bytes;
    if (files.hasFiles) {
      final path = a.pending ? (a.local.isEmpty ? null : a.local) : await media.file(a);
      if (path != null) bytes = await files.readBytes(path);
    } else if (a.pending) {
      final url = await media.localUrl(a);
      bytes = url != null ? (await http.get(Uri.parse(url))).bodyBytes : await media.pendingBytes(a);
    } else {
      final stream = await media.api.download(await media.url(a));
      final out = BytesBuilder(copy: false);
      await stream.forEach(out.add);
      bytes = out.takeBytes();
    }
    if (bytes == null) return const (drawing: null, hasPhoto: false);
    final opened = unpackDrawing(bytes);
    return (drawing: opened.drawing, hasPhoto: opened.photo != null);
  } catch (_) {
    return const (drawing: null, hasPhoto: false);
  }
}

/// Renders a drawing attachment live from its `chDw` strokes onto whatever
/// surface sits behind it. Marked-up photos (with `chBg`) and drawings whose
/// original bytes are unavailable (e.g. offline thumbnail cache) delegate to
/// [fallback].
class DrawingPreview extends ConsumerStatefulWidget {
  const DrawingPreview(
    this.attachment, {
    super.key,
    required this.fallback,
    this.fit = BoxFit.cover,
    this.width,
    this.height,
    this.placeholderHeight,
    this.ink,
  });

  final Attachment attachment;
  final WidgetBuilder fallback;
  final BoxFit fit;
  final double? width;
  final double? height;
  final double? placeholderHeight;

  /// Surface ink for [autoInk] strokes and paper rules; defaults to the
  /// active theme's `onSurface`.
  final Color? ink;

  @override
  ConsumerState<DrawingPreview> createState() => _DrawingPreviewState();
}

class _DrawingPreviewState extends ConsumerState<DrawingPreview> {
  Future<_Unpacked>? _future;
  String _key = '';

  @override
  Widget build(BuildContext context) {
    final a = widget.attachment;
    final cached = _cache[a.id];
    if (cached != null) return _show(context, cached);

    final media = ref.watch(mediaProvider);
    final key = '${a.id}/${a.pending}';
    if (media != null && key != _key) {
      _key = key;
      _future = _loadDrawing(media, a);
    }
    if (_future == null) return _placeholder(context);
    return FutureBuilder(
      future: _future,
      builder: (context, snap) {
        if (snap.connectionState != ConnectionState.done) return _placeholder(context);
        return _show(context, snap.data ?? const (drawing: null, hasPhoto: false));
      },
    );
  }

  Widget _show(BuildContext context, _Unpacked result) {
    final d = result.drawing;
    if (d == null || result.hasPhoto) return widget.fallback(context);
    final ink = widget.ink ?? Theme.of(context).colorScheme.onSurface;
    return DrawingCanvas(
      drawing: d,
      ink: ink,
      fit: widget.fit,
      width: widget.width,
      height: widget.height,
      semanticLabel: widget.attachment.name,
    );
  }

  Widget _placeholder(BuildContext context) => SizedBox(
    width: widget.width,
    height: widget.height ?? widget.placeholderHeight,
  );
}

/// Paints [drawing] directly as transparent-background vector paper and
/// strokes, adopting whatever surface sits behind it and resolving [autoInk]
/// to [ink].
class DrawingCanvas extends StatelessWidget {
  const DrawingCanvas({
    super.key,
    required this.drawing,
    required this.ink,
    this.fit = BoxFit.cover,
    this.width,
    this.height,
    this.semanticLabel,
  });

  final Drawing drawing;
  final Color ink;
  final BoxFit fit;
  final double? width;
  final double? height;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) => Semantics(
    image: true,
    label: semanticLabel,
    child: LayoutBuilder(
      builder: (context, box) {
        final aspect = drawing.width / math.max(1.0, drawing.height);
        final w = width != null && width!.isFinite
            ? width!
            : (box.maxWidth.isFinite ? box.maxWidth : drawing.width);
        final double h;
        if (height != null && height!.isFinite) {
          h = height!;
        } else if (box.hasTightHeight) {
          h = box.maxHeight;
        } else {
          final natural = w / aspect;
          h = box.maxHeight.isFinite ? math.min(natural, box.maxHeight) : natural;
        }
        return SizedBox(
          width: w,
          height: h,
          child: ClipRect(
            child: RepaintBoundary(
              child: CustomPaint(
                painter: _DrawingCanvasPainter(drawing, ink: ink, fit: fit),
                size: Size(w, h),
              ),
            ),
          ),
        );
      },
    ),
  );
}

class _DrawingCanvasPainter extends CustomPainter {
  const _DrawingCanvasPainter(this.drawing, {required this.ink, required this.fit});
  final Drawing drawing;
  final Color ink;
  final BoxFit fit;

  @override
  void paint(Canvas canvas, Size size) {
    if (size.isEmpty || drawing.width <= 0 || drawing.height <= 0) return;
    final page = Size(drawing.width, drawing.height);
    final fitted = applyBoxFit(fit, page, size);
    final src = Alignment.center.inscribe(fitted.source, Offset.zero & page);
    final dst = Alignment.center.inscribe(fitted.destination, Offset.zero & size);
    if (src.isEmpty || dst.isEmpty) return;
    final scale = dst.width / src.width;

    canvas
      ..save()
      ..clipRect(dst)
      ..translate(dst.left - src.left * scale, dst.top - src.top * scale)
      ..scale(scale);
    final screenDot = (1.35 * math.sqrt(scale)).clamp(0.85, 2.2);
    paintPaperRules(
      canvas,
      fit == BoxFit.cover ? src : Offset.zero & page,
      drawing.paper,
      ruleColor: paperRuleColor(ink),
      lineWidth: (1.0 / scale).clamp(0.7, 2.2),
      dotRadius: screenDot / scale,
    );
    paintStrokes(canvas, drawing.strokes, onSurface: ink);
    canvas.restore();
  }

  @override
  bool shouldRepaint(_DrawingCanvasPainter old) =>
      old.drawing != drawing || old.ink != ink || old.fit != fit;
}
