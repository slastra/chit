/// The drawing editor: a full-screen page of paper (or a photo) to draw
/// on with a pen, marker or highlighter, erase, and lasso strokes to move,
/// resize, copy or delete. Closing saves.
library;

import 'dart:async';
import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:perfect_freehand/perfect_freehand.dart';

import '../core/protocol.dart';
import '../data/media.dart';
import '../ui/expressive.dart';
import '../ui/feedback.dart';
import '../ui/haptics.dart';
import '../ui/layout.dart';
import 'drawing_file.dart';
import 'model.dart';
import 'render.dart';
import 'symbols.dart';

/// What the pointer does.
enum DrawTool {
  pen('Pen', Symbols.pen, Symbols.penFilled, LogicalKeyboardKey.keyP),
  marker('Marker', Symbols.marker, Symbols.marker, LogicalKeyboardKey.keyM),
  highlighter('Highlighter', Symbols.highlighter, Symbols.highlighterFilled, LogicalKeyboardKey.keyH),
  eraser('Eraser', Symbols.eraser, Symbols.eraserFilled, LogicalKeyboardKey.keyE),
  lasso('Select', Symbols.lasso, Symbols.lasso, LogicalKeyboardKey.keyL);

  const DrawTool(this.label, this.icon, this.selectedIcon, this.key);
  final String label;
  final String icon, selectedIcon;
  final LogicalKeyboardKey key;

  Brush? get brush => switch (this) {
    pen => Brush.pen,
    marker => Brush.marker,
    highlighter => Brush.highlighter,
    _ => null,
  };
}

/// Inks to choose from: dark enough to read on paper, and white for a
/// photo.
const inks = <int>[
  0xFF1F1F1F,
  0xFF5F6368,
  0xFFFFFFFF,
  0xFFD93025,
  0xFFE52592,
  0xFFF29900,
  0xFFFBD000,
  0xFF1E8E3E,
  0xFF12B5CB,
  0xFF1A73E8,
  0xFF9334E6,
  0xFF8D6E63,
];

/// Each brush's sizes, in page units (a page is 1000 across).
const sizes = <Brush, List<double>>{
  Brush.pen: [3, 5, 8, 12, 18],
  Brush.marker: [5, 9, 14, 20, 28],
  Brush.highlighter: [16, 24, 34, 46, 60],
};

/// Each brush's color and size, kept for the next drawing while the app
/// runs.
final _setting = <Brush, ({int color, double size})>{
  Brush.pen: (color: inks[0], size: sizes[Brush.pen]![1]),
  Brush.marker: (color: inks[9], size: sizes[Brush.marker]![1]),
  Brush.highlighter: (color: inks[6], size: sizes[Brush.highlighter]![1]),
};
var _lastTool = DrawTool.pen;

/// What a drawing is called when saved: a name that marks it as a drawing
/// (see [Attachment.isDrawing]) and says when.
String drawingFileName(DateTime when) => '$drawingName, ${_stamp(when)}.png';

String _stamp(DateTime d) {
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  String two(int n) => n.toString().padLeft(2, '0');
  return '${months[d.month - 1]} ${d.day} ${two(d.hour)}.${two(d.minute)}';
}

/// Opens the editor full screen. [source] is the file to open: a drawing
/// saved here (its strokes come back), or any other picture to draw over.
/// Null for a blank page. The answer is the saved PNG, or null when
/// nothing was drawn or changed.
Future<NewFile?> openDrawing(BuildContext context, {Future<Uint8List> Function()? source}) => Navigator.of(
  context,
  rootNavigator: true,
).push<NewFile>(MaterialPageRoute(fullscreenDialog: true, builder: (_) => DrawingEditor(source: source)));

class DrawingEditor extends StatefulWidget {
  const DrawingEditor({super.key, this.source});
  final Future<Uint8List> Function()? source;

  @override
  State<DrawingEditor> createState() => DrawingEditorState();
}

/// Why a picture couldn't be opened for drawing, in words to show.
final class DrawingLoadError implements Exception {
  const DrawingLoadError(this.message);
  final String message;

  @override
  String toString() => message;
}

/// The lasso and the selection's box: a fixed blue, since they sit on
/// white paper or a photo whatever the app's theme.
const selectionColor = Color(0xFF1A73E8);

/// The canvas, for tests.
@visibleForTesting
const pageKey = ValueKey('drawing-page');

enum _Drag { none, ink, erase, loop, move, scale, view }

@visibleForTesting
class DrawingEditorState extends State<DrawingEditor> {
  Drawing? _d;
  final _history = History();
  ui.Image? _photo;
  Uint8List? _photoBytes;
  String? _error;
  bool _saving = false;
  DrawTool _tool = _lastTool;

  /// The view: screen pixels per page unit, and where the page's corner
  /// is on screen. [_fitted] while untouched, so a resize fits it again.
  double _zoom = 1;
  Offset _pan = Offset.zero;
  bool _fitted = true;
  Size _viewSize = Size.zero;

  /// Repaints: the page when the view or the strokes change, the overlay
  /// (the line being drawn, the lasso, the selection) as the pointer moves.
  final _viewTick = ValueNotifier(0);
  final _inkTick = ValueNotifier(0);
  int _version = 0;

  /// The page with its finished strokes, recorded at [_pictureVersion].
  ui.Picture? _picture;
  int _pictureVersion = -1;

  // pointers
  final _touches = <int, Offset>{};
  int? _inkPointer;
  bool _stylusSeen = false;
  _Drag _drag = _Drag.none;
  ({double zoom, Offset pan, Offset focal, double span})? _gesture;

  // what the pointer is making
  List<PointVector>? _live;
  Brush _liveBrush = Brush.pen;
  final _erasing = <int>{};
  Offset? _lastErase;
  List<Offset>? _loop;

  // the selection, and how it is being moved or resized
  Set<int> _selected = const {};
  Rect _selBox = Rect.zero;
  Offset _dragFrom = Offset.zero;
  double _selScale = 1;
  Offset _selShift = Offset.zero;

  Drawing? get drawing => _d;
  History get history => _history;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _viewTick.dispose();
    _inkTick.dispose();
    _photo?.dispose();
    _picture?.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    final source = widget.source;
    if (source == null) return;
    try {
      final bytes = await source();
      final opened = unpackDrawing(bytes);
      final photo = opened.photo == null ? null : await decodePicture(opened.photo!);
      if (!mounted) {
        photo?.dispose();
        return;
      }
      setState(() {
        _photo = photo;
        _photoBytes = opened.photo;
        _d =
            opened.drawing ??
            Drawing(height: photo == null ? pageWidth : pageWidth * photo.height / math.max(1, photo.width));
        _fitted = true;
        _version++;
      });
    } catch (e) {
      if (mounted) setState(() => _error = e is DrawingLoadError ? e.message : "That picture couldn't be opened here.");
    }
  }

  // ---- view ------------------------------------------------------------------

  void _layout(Size size) {
    if (size == _viewSize || size.isEmpty) return;
    _viewSize = size;
    if (widget.source == null && _d == null) {
      // a blank page fills the window, and grows down as it is drawn on
      _d = Drawing(height: math.max(pageWidth * 0.5, size.height * pageWidth / size.width));
    }
    if (_fitted) _fit();
  }

  void _fit() {
    final d = _d;
    if (d == null || _viewSize.isEmpty) return;
    final across = _viewSize.width / d.width;
    final whole = math.min(across, _viewSize.height / d.height);
    // a tall page fits its width and scrolls; a short one shows whole
    _zoom = d.height * across > _viewSize.height * 1.2 ? across : whole;
    _pan = Offset((_viewSize.width - d.width * _zoom) / 2, math.max(0, (_viewSize.height - d.height * _zoom) / 2));
    _fitted = true;
  }

  double get _minZoom {
    final d = _d;
    if (d == null) return 0.1;
    return 0.5 * math.min(_viewSize.width / d.width, _viewSize.height / d.height);
  }

  double get _maxZoom => 8 * (_viewSize.width / pageWidth);

  double _clampZoom(double z) => z.clamp(_minZoom, math.max(_minZoom, _maxZoom));

  void _setView(double zoom, Offset pan) {
    final d = _d;
    if (d == null) return;
    _zoom = _clampZoom(zoom);
    // keep some of the page in view whatever the pan
    final w = d.width * _zoom, h = d.height * _zoom;
    final slack = 80.0;
    double keep(double v, double extent, double view) => extent + 2 * slack <= view
        ? (view - extent) / 2
        : v.clamp(math.min(view - extent - slack, slack), math.max(view - extent - slack, slack));
    _pan = Offset(keep(pan.dx, w, _viewSize.width), keep(pan.dy, h, _viewSize.height));
    _fitted = false;
    _viewTick.value++;
  }

  void _zoomAround(Offset focal, double factor) {
    final z = _clampZoom(_zoom * factor);
    _setView(z, focal - (focal - _pan) * (z / _zoom));
  }

  Offset _toPage(Offset screen) => (screen - _pan) / _zoom;

  /// Where a point on the page is on screen, within the canvas.
  @visibleForTesting
  Offset toScreen(Offset page) => page * _zoom + _pan;

  // ---- pointers --------------------------------------------------------------

  bool _stylus(PointerEvent e) => e.kind == PointerDeviceKind.stylus || e.kind == PointerDeviceKind.invertedStylus;

  void _down(PointerDownEvent e) {
    if (_d == null || _saving) return;
    if (_stylus(e)) _stylusSeen = true;
    final touch = e.kind == PointerDeviceKind.touch;
    final middle = e.kind == PointerDeviceKind.mouse && e.buttons & kMiddleMouseButton != 0;
    if (touch || middle) _touches[e.pointer] = e.localPosition;

    // a second finger while the first was drawing: it was a pinch
    if (touch && _touches.length > 1 && _inkPointer != null && _drag != _Drag.view) {
      _abort();
    }
    final draws =
        _inkPointer == null &&
        !middle &&
        (!touch || (!_stylusSeen && _touches.length == 1)) &&
        (e.kind != PointerDeviceKind.mouse || e.buttons & kPrimaryMouseButton != 0);
    if (draws) {
      _inkPointer = e.pointer;
      _begin(e);
    } else if (_touches.isNotEmpty && _inkPointer == null) {
      _drag = _Drag.view;
      _startGesture();
    }
  }

  void _move(PointerMoveEvent e) {
    if (e.pointer == _inkPointer) {
      _extend(e);
    } else if (_touches.containsKey(e.pointer)) {
      _touches[e.pointer] = e.localPosition;
      if (_drag == _Drag.view) _updateGesture();
    }
  }

  void _up(PointerEvent e, {bool cancelled = false}) {
    if (e.pointer == _inkPointer) {
      _inkPointer = null;
      cancelled ? _abort() : _end();
    }
    if (_touches.remove(e.pointer) != null) {
      if (_touches.isEmpty) {
        if (_drag == _Drag.view) _drag = _Drag.none;
        _gesture = null;
      } else if (_drag == _Drag.view) {
        _startGesture(); // one finger lifted from a pinch: carry on panning
      }
    }
  }

  void _startGesture() {
    final pts = _touches.values.toList();
    final focal = pts.fold(Offset.zero, (a, b) => a + b) / pts.length.toDouble();
    final span = pts.length > 1 ? (pts[0] - pts[1]).distance : 0.0;
    _gesture = (zoom: _zoom, pan: _pan, focal: focal, span: span);
  }

  void _updateGesture() {
    final g = _gesture;
    if (g == null) return;
    final pts = _touches.values.toList();
    final focal = pts.fold(Offset.zero, (a, b) => a + b) / pts.length.toDouble();
    var zoom = g.zoom;
    if (pts.length > 1 && g.span > 0) zoom = g.zoom * (pts[0] - pts[1]).distance / g.span;
    zoom = _clampZoom(zoom);
    _setView(zoom, focal - (g.focal - g.pan) * (zoom / g.zoom));
  }

  void _signal(PointerSignalEvent e) {
    if (_d == null) return;
    if (e is PointerScrollEvent) {
      final keys = HardwareKeyboard.instance;
      if (keys.isControlPressed || keys.isMetaPressed) {
        _zoomAround(e.localPosition, math.exp(-e.scrollDelta.dy / 400));
      } else {
        final delta = keys.isShiftPressed ? Offset(e.scrollDelta.dy, e.scrollDelta.dx) : e.scrollDelta;
        _setView(_zoom, _pan - delta);
      }
    } else if (e is PointerScaleEvent) {
      _zoomAround(e.localPosition, e.scale);
    }
  }

  // a trackpad's two-finger pan and pinch
  ({double zoom, Offset pan})? _trackpad;
  void _panZoomStart(PointerPanZoomStartEvent e) => _trackpad = (zoom: _zoom, pan: _pan);
  void _panZoomUpdate(PointerPanZoomUpdateEvent e) {
    final t = _trackpad;
    if (t == null) return;
    final zoom = _clampZoom(t.zoom * e.scale);
    final focal = e.localPosition;
    final anchored = focal - (focal - t.pan) * (zoom / t.zoom);
    _setView(zoom, anchored + e.pan);
  }

  // ---- what the pointer makes -------------------------------------------------

  double? _pressure(PointerEvent e) {
    if (!_stylus(e)) return null;
    final span = e.pressureMax - e.pressureMin;
    return (span > 0 ? (e.pressure - e.pressureMin) / span : e.pressure).clamp(0.05, 1.0);
  }

  void _begin(PointerDownEvent e) {
    final p = _toPage(e.localPosition);
    final tool = e.kind == PointerDeviceKind.invertedStylus ? DrawTool.eraser : _tool;
    switch (tool) {
      case DrawTool.eraser:
        _clearSelection();
        _drag = _Drag.erase;
        _erasing.clear();
        _lastErase = p;
        _eraseAt(p);
      case DrawTool.lasso:
        if (_selected.isNotEmpty) {
          if (_handleHit(e.localPosition)) {
            _drag = _Drag.scale;
            _dragFrom = p;
            return;
          }
          if (_selBox.inflate(12 / _zoom).contains(p)) {
            _drag = _Drag.move;
            _dragFrom = p;
            return;
          }
        }
        _clearSelection();
        _drag = _Drag.loop;
        _loop = [p];
      case DrawTool.pen || DrawTool.marker || DrawTool.highlighter:
        _clearSelection();
        _drag = _Drag.ink;
        _liveBrush = tool.brush!;
        _live = [PointVector(p.dx, p.dy, _pressure(e))];
    }
    _inkTick.value++;
  }

  void _extend(PointerMoveEvent e) {
    final p = _toPage(e.localPosition);
    switch (_drag) {
      case _Drag.ink:
        final live = _live!;
        // closer than half a screen pixel adds nothing but weight
        if ((live.last - p).distance * _zoom < 0.5) return;
        live.add(PointVector(p.dx, p.dy, _pressure(e) ?? (live.first.pressure == null ? null : 0.5)));
      case _Drag.erase:
        // along the way, so a quick swipe misses nothing between events
        final from = _lastErase ?? p;
        final step = math.max(1.0, _eraseRadius / 2);
        final n = ((p - from).distance / step).ceil();
        for (var i = 1; i <= n; i++) {
          _eraseAt(Offset.lerp(from, p, i / n)!);
        }
        _lastErase = p;
      case _Drag.loop:
        _loop!.add(p);
      case _Drag.move:
        _selShift = p - _dragFrom;
      case _Drag.scale:
        final o = _selBox.topLeft;
        final w = math.max(_selBox.width, 1.0), h = math.max(_selBox.height, 1.0);
        final grabbed = _dragFrom - o;
        final now = p - o;
        final s = ((now.dx / math.max(grabbed.dx, 1)) * w + (now.dy / math.max(grabbed.dy, 1)) * h) / (w + h);
        _selScale = s.clamp(0.1, 10.0);
        _selShift = o * (1 - _selScale);
      case _Drag.none || _Drag.view:
        return;
    }
    _inkTick.value++;
  }

  double get _eraseRadius => (_stylusSeen ? 8 : 14) / _zoom;

  void _eraseAt(Offset p) {
    for (final s in _d!.touching(p, _eraseRadius)) {
      if (_erasing.add(s.id)) {
        _version++;
        _viewTick.value++;
      }
    }
  }

  void _end() {
    final d = _d!;
    switch (_drag) {
      case _Drag.ink:
        final pts = _live!;
        final setting = _setting[_liveBrush]!;
        _commit(
          Added([Stroke(id: d.nextId, brush: _liveBrush, color: setting.color, size: setting.size, points: pts)]),
        );
        _grow(pts);
      case _Drag.erase:
        if (_erasing.isNotEmpty) {
          _commit(
            Removed([
              for (final s in d.strokes)
                if (_erasing.contains(s.id)) s,
            ], d),
          );
        }
      case _Drag.loop:
        final picked = d.inside(_loop!);
        if (picked.isNotEmpty) tick();
        _select(picked);
      case _Drag.move || _Drag.scale:
        if (_selScale != 1 || _selShift != Offset.zero) {
          final before = [
            for (final s in d.strokes)
              if (_selected.contains(s.id)) s,
          ];
          final after = [for (final s in before) s.copy(scale: _selScale, shift: _selShift)];
          _commit(Replaced(before, after));
          _select(after);
        }
      case _Drag.none || _Drag.view:
        break;
    }
    _reset();
  }

  /// Drops whatever the pointer was making (a second finger came down).
  void _abort() {
    if (_erasing.isNotEmpty) _version++;
    _reset();
    _inkPointer = null;
  }

  void _reset() {
    _drag = _Drag.none;
    _live = null;
    _loop = null;
    _erasing.clear();
    _lastErase = null;
    _selScale = 1;
    _selShift = Offset.zero;
    _inkTick.value++;
    _viewTick.value++;
  }

  /// A blank page grows down as it is drawn near its foot.
  void _grow(List<PointVector> pts) {
    final d = _d!;
    if (_photo != null || pts.isEmpty) return;
    final bottom = pts.map((p) => p.y).reduce(math.max);
    final screen = _viewSize.height / _zoom;
    if (bottom > d.height - screen * 0.2) {
      setState(() {
        d.height = math.min(20000, bottom + screen * 0.6);
        _version++;
      });
    }
  }

  void _commit(Edit c) {
    setState(() {
      _history.record(_d!, c);
      _version++;
    });
    _viewTick.value++;
  }

  // ---- selection -------------------------------------------------------------

  void _select(List<Stroke> strokes) {
    setState(() {
      _selected = {for (final s in strokes) s.id};
      _selBox = boundsOf(strokes);
      _version++;
    });
  }

  void _clearSelection() {
    if (_selected.isEmpty) return;
    setState(() {
      _selected = const {};
      _version++;
    });
  }

  Rect get _selScreen {
    final r = _selBox;
    final shown = Rect.fromPoints(r.topLeft * _selScale + _selShift, r.bottomRight * _selScale + _selShift);
    return Rect.fromPoints(shown.topLeft * _zoom + _pan, shown.bottomRight * _zoom + _pan).inflate(8);
  }

  bool _handleHit(Offset screen) => (screen - _selScreen.bottomRight).distance <= 24;

  void _deleteSelected() {
    final d = _d!;
    final gone = [
      for (final s in d.strokes)
        if (_selected.contains(s.id)) s,
    ];
    if (gone.isEmpty) return;
    _commit(Removed(gone, d));
    _clearSelection();
  }

  void _duplicateSelected() {
    final d = _d!;
    var id = d.nextId;
    final copies = [
      for (final s in d.strokes)
        if (_selected.contains(s.id)) s.copy(id: id++, shift: const Offset(24, 24)),
    ];
    if (copies.isEmpty) return;
    _commit(Added(copies));
    _select(copies);
  }

  // ---- history ---------------------------------------------------------------

  void _undo() {
    if (_d == null) return;
    setState(() {
      _selected = const {};
      if (_history.undo(_d!)) _version++;
    });
    _viewTick.value++;
  }

  void _redo() {
    if (_d == null) return;
    setState(() {
      _selected = const {};
      if (_history.redo(_d!)) _version++;
    });
    _viewTick.value++;
  }

  void _clearPage() {
    final d = _d;
    if (d == null || d.isEmpty) return;
    _clearSelection();
    _commit(Removed(List.of(d.strokes), d));
    showUndo('Page cleared', _undo);
  }

  void _setPaper(Paper p) {
    final d = _d;
    if (d == null || d.paper == p) return;
    _commit(PaperChanged(d.paper, p));
  }

  void _setTool(DrawTool t) {
    if (t == _tool) return;
    tick();
    if (t != DrawTool.lasso) _clearSelection();
    // the next drawing starts with the last brush (not the eraser or lasso)
    if (t.brush != null) _lastTool = t;
    setState(() => _tool = t);
  }

  // ---- leaving ---------------------------------------------------------------

  /// Saves (when anything changed) and closes.
  Future<void> close() async {
    final d = _d;
    if (_saving) return;
    if (d == null || !_history.changed || (d.isEmpty && _photo == null)) {
      Navigator.pop(context);
      return;
    }
    setState(() => _saving = true);
    try {
      final png = await exportDrawing(d, photo: _photo, photoBytes: _photoBytes);
      if (!mounted) return;
      bump();
      Navigator.pop<NewFile>(context, (
        name: drawingFileName(DateTime.now()),
        size: png.length,
        path: null,
        bytes: png,
      ));
    } catch (e) {
      if (!mounted) return;
      setState(() => _saving = false);
      showMessage("Couldn't save the drawing");
    }
  }

  Future<void> _discard() async {
    if (_history.changed) {
      final sure = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Discard changes?'),
          content: const Text('What you drew since opening this goes.'),
          actions: [
            TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Keep drawing')),
            TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Discard')),
          ],
        ),
      );
      if (sure != true) return;
    }
    if (mounted) Navigator.pop(context);
  }

  // ---- color and size ----------------------------------------------------------

  Future<void> _pickInk() async {
    final brush = _tool.brush;
    if (brush == null) return;
    await showAdaptive<void>(
      context,
      maxWidth: 400,
      maxHeight: 420,
      build: (context, inDialog) =>
          _InkPicker(brush: brush, inDialog: inDialog, onChanged: (s) => setState(() => _setting[brush] = s)),
    );
  }

  // ---- building ----------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final d = _d;
    final selecting = _selected.isNotEmpty;
    return PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) unawaited(close());
      },
      child: CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.keyZ, control: true): _undo,
          const SingleActivator(LogicalKeyboardKey.keyZ, meta: true): _undo,
          const SingleActivator(LogicalKeyboardKey.keyZ, control: true, shift: true): _redo,
          const SingleActivator(LogicalKeyboardKey.keyZ, meta: true, shift: true): _redo,
          const SingleActivator(LogicalKeyboardKey.keyY, control: true): _redo,
          const SingleActivator(LogicalKeyboardKey.escape): () => selecting ? _clearSelection() : unawaited(close()),
          if (selecting) ...{
            const SingleActivator(LogicalKeyboardKey.delete): _deleteSelected,
            const SingleActivator(LogicalKeyboardKey.backspace): _deleteSelected,
            const SingleActivator(LogicalKeyboardKey.keyD, control: true): _duplicateSelected,
          },
          for (final t in DrawTool.values) SingleActivator(t.key): () => _setTool(t),
        },
        child: Focus(
          autofocus: true,
          child: Scaffold(
            backgroundColor: scheme.surfaceContainerHigh,
            appBar: AppBar(
              backgroundColor: scheme.surfaceContainerHigh,
              leading: IconButton(
                tooltip: 'Done',
                icon: const Icon(Icons.arrow_back),
                onPressed: _saving ? null : () => unawaited(close()),
              ),
              title: Text(_photo != null && (d?.isEmpty ?? true) ? 'Mark up' : drawingName),
              actions: [
                IconButton(
                  tooltip: 'Undo',
                  icon: const Icon(Icons.undo),
                  onPressed: _history.canUndo && !_saving ? _undo : null,
                ),
                IconButton(
                  tooltip: 'Redo',
                  icon: const Icon(Icons.redo),
                  onPressed: _history.canRedo && !_saving ? _redo : null,
                ),
                _MoreMenu(
                  paper: d?.paper,
                  onPaper: _photo == null ? _setPaper : null,
                  onClear: d == null || d.isEmpty ? null : _clearPage,
                  onDiscard: _discard,
                ),
                const SizedBox(width: 4),
              ],
            ),
            body: _body(scheme),
          ),
        ),
      ),
    );
  }

  Widget _body(ColorScheme scheme) {
    if (_error case final e?) {
      return Center(
        child: Text(e, style: TextStyle(color: scheme.onSurfaceVariant)),
      );
    }
    return LayoutBuilder(
      builder: (context, box) {
        _layout(box.biggest);
        final d = _d;
        if (d == null) return const Center(child: LoadingIndicator());
        final selecting = _selected.isNotEmpty && _drag != _Drag.move && _drag != _Drag.scale;
        return Stack(
          children: [
            Positioned.fill(
              child: Semantics(
                label: 'Drawing page',
                child: MouseRegion(
                  cursor: SystemMouseCursors.precise,
                  child: Listener(
                    key: pageKey,
                    behavior: HitTestBehavior.opaque,
                    onPointerDown: _down,
                    onPointerMove: _move,
                    onPointerUp: _up,
                    onPointerCancel: (e) => _up(e, cancelled: true),
                    onPointerSignal: _signal,
                    onPointerPanZoomStart: _panZoomStart,
                    onPointerPanZoomUpdate: _panZoomUpdate,
                    onPointerPanZoomEnd: (_) => _trackpad = null,
                    child: RepaintBoundary(
                      child: CustomPaint(
                        isComplex: true,
                        painter: _PagePainter(this, shadow: scheme.shadow),
                        foregroundPainter: _OverlayPainter(this, accent: selectionColor),
                        size: Size.infinite,
                      ),
                    ),
                  ),
                ),
              ),
            ),
            if (_saving) const Positioned.fill(child: Center(child: LoadingIndicator())),
            Positioned(
              left: 16,
              right: 16,
              bottom: 16 + MediaQuery.paddingOf(context).bottom,
              child: Center(
                child: AnimatedSwitcher(
                  duration: Durations.short4,
                  child: selecting ? _selectionBar() : _toolBar(scheme),
                ),
              ),
            ),
          ],
        );
      },
    );
  }

  Widget _toolBar(ColorScheme scheme) {
    final brush = _tool.brush;
    final setting = brush == null ? null : _setting[brush]!;
    return FloatingToolbar(
      key: const ValueKey('tools'),
      children: [
        for (final t in DrawTool.values)
          IconButton(
            tooltip: t.label,
            isSelected: t == _tool,
            style: IconButton.styleFrom(
              backgroundColor: t == _tool ? scheme.secondaryContainer : null,
              foregroundColor: t == _tool ? scheme.onSecondaryContainer : null,
            ),
            icon: SymbolIcon(t == _tool ? t.selectedIcon : t.icon),
            onPressed: () => _setTool(t),
          ),
        if (setting != null) ...[
          SizedBox(height: 32, child: VerticalDivider(width: 8, color: scheme.outlineVariant)),
          IconButton(
            tooltip: 'Color and size',
            onPressed: _pickInk,
            icon: _InkDot(color: Color(setting.color), size: setting.size, brush: brush!, outline: scheme.outline),
          ),
        ],
      ],
    );
  }

  Widget _selectionBar() => FloatingToolbar(
    key: const ValueKey('selection'),
    vibrant: true,
    children: [
      IconButton(tooltip: 'Done', icon: const Icon(Icons.close), onPressed: _clearSelection),
      Padding(padding: const EdgeInsets.symmetric(horizontal: 4), child: Text('${_selected.length} selected')),
      IconButton(tooltip: 'Duplicate', icon: const Icon(Icons.copy_all_outlined), onPressed: _duplicateSelected),
      IconButton(tooltip: 'Delete', icon: const Icon(Icons.delete_outline), onPressed: _deleteSelected),
    ],
  );
}

/// The page and everything finished on it, recorded once per change and
/// replayed as the view moves.
class _PagePainter extends CustomPainter {
  _PagePainter(this.s, {required this.shadow}) : super(repaint: s._viewTick);
  final DrawingEditorState s;
  final Color shadow;

  ui.Picture _pictureOf(Drawing d) {
    if (s._picture case final p? when s._pictureVersion == s._version) return p;
    s._picture?.dispose();
    final rec = ui.PictureRecorder();
    final canvas = Canvas(rec);
    paintPaper(canvas, d, photo: s._photo);
    // strokes being erased, or selected (drawn by the overlay as they move)
    paintStrokes(canvas, d.strokes, skip: {...s._erasing, ...s._selected});
    s._pictureVersion = s._version;
    return s._picture = rec.endRecording();
  }

  @override
  void paint(Canvas canvas, Size size) {
    final d = s._d;
    if (d == null) return;
    final page = s._pan & Size(d.width * s._zoom, d.height * s._zoom);
    canvas.drawShadow(Path()..addRect(page), shadow, 2, false);
    canvas
      ..save()
      ..clipRect(page)
      ..translate(s._pan.dx, s._pan.dy)
      ..scale(s._zoom)
      ..drawPicture(_pictureOf(d))
      ..restore();
  }

  @override
  bool shouldRepaint(_PagePainter old) => true;
}

/// What moves with the pointer: the stroke being drawn, the lasso's loop,
/// and the selection with its box and resize handle.
class _OverlayPainter extends CustomPainter {
  _OverlayPainter(this.s, {required this.accent}) : super(repaint: Listenable.merge([s._inkTick, s._viewTick]));
  final DrawingEditorState s;
  final Color accent;

  @override
  void paint(Canvas canvas, Size size) {
    final d = s._d;
    if (d == null) return;
    final page = s._pan & Size(d.width * s._zoom, d.height * s._zoom);
    canvas
      ..save()
      ..clipRect(page)
      ..translate(s._pan.dx, s._pan.dy)
      ..scale(s._zoom);
    if (s._selected.isNotEmpty) {
      canvas
        ..save()
        ..translate(s._selShift.dx, s._selShift.dy)
        ..scale(s._selScale);
      for (final st in d.strokes) {
        if (s._selected.contains(st.id)) paintStroke(canvas, st);
      }
      canvas.restore();
    }
    if (s._live case final pts?) {
      final setting = _setting[s._liveBrush]!;
      paintStroke(
        canvas,
        Stroke(id: -1, brush: s._liveBrush, color: setting.color, size: setting.size, points: pts),
        live: true,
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
        ..drawCircle(box.bottomRight, 4, Paint()..color = const Color(0xFFFFFFFF));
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

/// A brush's color and size.
class _InkPicker extends StatefulWidget {
  const _InkPicker({required this.brush, required this.inDialog, required this.onChanged});
  final Brush brush;
  final bool inDialog;
  final ValueChanged<({int color, double size})> onChanged;

  @override
  State<_InkPicker> createState() => _InkPickerState();
}

class _InkPickerState extends State<_InkPicker> {
  late var _s = _setting[widget.brush]!;

  void _set(({int color, double size}) s) {
    tick();
    setState(() => _s = s);
    widget.onChanged(s);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final name = switch (widget.brush) {
      Brush.pen => 'Pen',
      Brush.marker => 'Marker',
      Brush.highlighter => 'Highlighter',
    };
    return SafeArea(
      child: Padding(
        padding: EdgeInsets.fromLTRB(24, widget.inDialog ? 24 : 0, 24, 24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(name, style: theme.textTheme.titleLarge),
            const SizedBox(height: 16),
            Text('Color', style: theme.textTheme.labelLarge?.copyWith(color: scheme.onSurfaceVariant)),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final c in inks)
                  _Swatch(
                    color: Color(c),
                    selected: c == _s.color,
                    outline: scheme.outlineVariant,
                    ring: scheme.primary,
                    onTap: () => _set((color: c, size: _s.size)),
                  ),
              ],
            ),
            const SizedBox(height: 20),
            Text('Size', style: theme.textTheme.labelLarge?.copyWith(color: scheme.onSurfaceVariant)),
            const SizedBox(height: 8),
            Row(
              spacing: 8,
              children: [
                for (final (i, size) in sizes[widget.brush]!.indexed)
                  Semantics(
                    button: true,
                    selected: size == _s.size,
                    label: 'Size ${i + 1}',
                    child: InkResponse(
                      onTap: () => _set((color: _s.color, size: size)),
                      radius: 24,
                      child: Container(
                        width: 44,
                        height: 44,
                        decoration: BoxDecoration(
                          shape: BoxShape.circle,
                          color: size == _s.size ? scheme.secondaryContainer : null,
                        ),
                        child: Center(
                          child: Container(
                            width: 6.0 + i * 5,
                            height: 6.0 + i * 5,
                            decoration: BoxDecoration(
                              shape: BoxShape.circle,
                              color: Color(_s.color) == const Color(0xFFFFFFFF) ? scheme.onSurface : Color(_s.color),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
              ],
            ),
          ],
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
  });
  final Color color;
  final bool selected;
  final Color outline, ring;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) => Semantics(
    button: true,
    selected: selected,
    label: 'Ink color',
    child: InkResponse(
      onTap: onTap,
      radius: 24,
      child: Container(
        width: 40,
        height: 40,
        padding: const EdgeInsets.all(3),
        decoration: BoxDecoration(
          shape: BoxShape.circle,
          border: Border.all(color: selected ? ring : Colors.transparent, width: 2),
        ),
        child: Container(
          decoration: BoxDecoration(
            color: color,
            shape: BoxShape.circle,
            border: Border.all(color: outline),
          ),
          child: selected
              ? Icon(
                  Icons.check,
                  size: 18,
                  color: ThemeData.estimateBrightnessForColor(color) == Brightness.dark ? Colors.white : Colors.black,
                )
              : null,
        ),
      ),
    ),
  );
}

/// The overflow menu: the paper, clearing the page, and leaving without
/// saving.
class _MoreMenu extends StatelessWidget {
  const _MoreMenu({required this.paper, required this.onPaper, required this.onClear, required this.onDiscard});
  final Paper? paper;
  final ValueChanged<Paper>? onPaper;
  final VoidCallback? onClear;
  final VoidCallback onDiscard;

  @override
  Widget build(BuildContext context) => MenuAnchor(
    style: segmentedMenuStyle,
    builder: (context, ctl, _) => IconButton(
      tooltip: 'More',
      icon: const Icon(Icons.more_vert),
      onPressed: () => ctl.isOpen ? ctl.close() : ctl.open(),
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
            if (onClear != null)
              SegmentedMenuItem(icon: Icons.layers_clear_outlined, label: 'Clear page', onPressed: onClear!),
            SegmentedMenuItem(icon: Icons.delete_outline, label: 'Discard changes', onPressed: onDiscard),
          ],
        ],
      ),
    ],
  );
}
