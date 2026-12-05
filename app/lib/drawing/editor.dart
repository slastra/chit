/// The drawing editor: a full-bleed surface canvas (or a photo) to draw on
/// with a pen, marker or highlighter, erase, and lasso strokes to move,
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
import '../ui/theme.dart';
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

/// Curated accent inks that read clearly on light, dark, dynamic, and colored
/// Material surfaces alike. On surface drawings, [autoInk] leads the palette
/// (adopting `onSurface` / `onPrimaryContainer`); on photos, black and white
/// lead instead.
const inks = <int>[
  0xFF7A808A,
  0xFFE05252,
  0xFFE84A98,
  0xFFF29900,
  0xFFF5C400,
  0xFF2E9E52,
  0xFF16B5C9,
  0xFF3B82F6,
  0xFF9B5DE5,
  0xFFA67C52,
];

const _photoInks = <int>[0xFF1F1F1F, 0xFFFFFFFF, ...inks];
const _surfaceInks = <int>[autoInk, ...inks];

/// Each brush's sizes, in page units (a page is 1000 across).
const sizes = <Brush, List<double>>{
  Brush.pen: [3, 5, 8, 12, 18],
  Brush.marker: [5, 9, 14, 20, 28],
  Brush.highlighter: [16, 24, 34, 46, 60],
};

/// Each brush's color and size, kept for the next drawing while the app
/// runs. Pen defaults to [autoInk] so neutral strokes adapt to every surface.
final _setting = <Brush, ({int color, double size})>{
  Brush.pen: (color: autoInk, size: sizes[Brush.pen]![1]),
  Brush.marker: (color: 0xFF3B82F6, size: sizes[Brush.marker]![1]),
  Brush.highlighter: (color: 0xFFF5C400, size: sizes[Brush.highlighter]![1]),
};
var _lastTool = DrawTool.pen;
var _lastPaper = Paper.dots;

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
/// Null for a blank page. Pass [theme] to adopt a colored note's surface.
/// The answer is the saved PNG, or null when nothing was drawn or changed.
Future<NewFile?> openDrawing(
  BuildContext context, {
  Future<Uint8List> Function()? source,
  ThemeData? theme,
}) => Navigator.of(context, rootNavigator: true).push<NewFile>(
  MaterialPageRoute(
    fullscreenDialog: true,
    builder: (_) {
      final editor = DrawingEditor(source: source);
      return theme == null ? editor : Theme(data: theme, child: editor);
    },
  ),
);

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

/// The lasso and selection box on a photo: a fixed blue that reads over
/// arbitrary imagery. On a themed surface canvas, `colorScheme.primary` is used.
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

  /// Whether the floating brush color/size tray above the toolbar is open.
  bool _trayOpen = false;

  /// Held Spacebar on desktop for Figma/Excalidraw-style canvas panning.
  bool _spaceDown = false;

  /// The view: screen pixels per page unit, and where the page's corner
  /// is on screen. [_fitted] while untouched, so a resize fits it again.
  double _zoom = 1;
  double _fitZoom = 1;
  Offset _pan = Offset.zero;
  bool _fitted = true;
  Size _viewSize = Size.zero;

  /// Repaints: the page when the view or the strokes change, the overlay
  /// (the line being drawn, the lasso, the selection) as the pointer moves.
  final _viewTick = ValueNotifier(0);
  final _inkTick = ValueNotifier(0);
  int _version = 0;

  /// The finished strokes (and photo, when marking up), recorded at
  /// [_pictureVersion] so panning and zooming stay 120fps.
  ui.Picture? _picture;
  int _pictureVersion = -1;
  int _pictureInk = 0;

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
    HardwareKeyboard.instance.addHandler(_onSpaceKey);
    unawaited(_load());
  }

  @override
  void dispose() {
    HardwareKeyboard.instance.removeHandler(_onSpaceKey);
    _viewTick.dispose();
    _inkTick.dispose();
    _photo?.dispose();
    _picture?.dispose();
    super.dispose();
  }

  bool _onSpaceKey(KeyEvent e) {
    if (e.logicalKey != LogicalKeyboardKey.space || !mounted) return false;
    final down = e is KeyDownEvent || e is KeyRepeatEvent;
    if (down != _spaceDown) setState(() => _spaceDown = down);
    return false;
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
    } catch (e, st) {
      debugPrint('Drawing load failed: $e\n$st');
      if (mounted) setState(() => _error = e is DrawingLoadError ? e.message : "That picture couldn't be opened here.");
    }
  }

  /// Active palette: [autoInk] + accents for surface drawings, black/white +
  /// accents for photo markup.
  List<int> get _palette => _photo == null ? _surfaceInks : _photoInks;

  /// Effective stored color for a brush in the current mode: photos always
  /// store concrete ink rather than [autoInk].
  int _activeColor(Brush brush) {
    final c = _setting[brush]!.color;
    if (_photo != null && c == autoInk) return _photoInks[0];
    if (_photo == null && (c == 0xFF1F1F1F || c == 0xFFFFFFFF)) return autoInk;
    return c;
  }

  Color _displayColor(int color, ColorScheme scheme) => resolveInk(color, scheme.onSurface);

  // ---- view ------------------------------------------------------------------

  void _layout(Size size) {
    if (size == _viewSize || size.isEmpty) return;
    _viewSize = size;
    if (widget.source == null && _d == null) {
      // A blank canvas matches the viewport aspect ratio 1:1 (no minimum
      // height floor that causes pillarboxes on widescreen desktops) and
      // starts on the dot grid.
      _d = Drawing(height: size.height * pageWidth / size.width, paper: _lastPaper);
    } else if (widget.source == null && _d != null && _d!.isEmpty && _photo == null && _fitted) {
      // Resizing an untouched blank window keeps it filling edge-to-edge.
      _d!.height = size.height * pageWidth / size.width;
      _version++;
    }
    if (_fitted) _fit();
  }

  void _fit({bool notify = false}) {
    final d = _d;
    if (d == null || _viewSize.isEmpty) return;
    if (_photo != null) {
      // Photos sit centered with subtle breathing room around their edges.
      const pad = 16.0;
      final availW = math.max(1.0, _viewSize.width - pad * 2);
      final availH = math.max(1.0, _viewSize.height - pad * 2);
      _zoom = _fitZoom = math.min(availW / d.width, availH / d.height);
      _pan = Offset((_viewSize.width - d.width * _zoom) / 2, (_viewSize.height - d.height * _zoom) / 2);
    } else {
      // Surface drawings always span 100% of the viewport width edge-to-edge:
      // taller pages scroll down, shorter ones center vertically with the
      // dot grid continuing seamlessly above and below.
      _zoom = _fitZoom = _viewSize.width / d.width;
      _pan = Offset(0, math.max(0, (_viewSize.height - d.height * _zoom) / 2));
    }
    _fitted = true;
    if (notify) {
      setState(() {});
      _viewTick.value++;
    }
  }

  double get _minZoom {
    final d = _d;
    if (d == null) return 0.1;
    return 0.4 * math.min(_viewSize.width / d.width, _viewSize.height / d.height);
  }

  double get _maxZoom => 8 * (_viewSize.width / pageWidth);

  double _clampZoom(double z) => z.clamp(_minZoom, math.max(_minZoom, _maxZoom));

  void _setView(double zoom, Offset pan) {
    final d = _d;
    if (d == null) return;
    final wasFitted = _fitted;
    _zoom = _clampZoom(zoom);
    // keep some of the page in view whatever the pan
    final w = d.width * _zoom, h = d.height * _zoom;
    final slack = _photo == null ? math.max(160.0, _viewSize.width * 0.25) : 80.0;
    double keep(double v, double extent, double view) => extent + 2 * slack <= view
        ? (view - extent) / 2
        : v.clamp(math.min(view - extent - slack, slack), math.max(view - extent - slack, slack));
    _pan = Offset(keep(pan.dx, w, _viewSize.width), keep(pan.dy, h, _viewSize.height));
    _fitted = false;
    _viewTick.value++;
    if (wasFitted) setState(() {});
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
    if (_trayOpen) setState(() => _trayOpen = false);
    if (_stylus(e)) _stylusSeen = true;
    final touch = e.kind == PointerDeviceKind.touch;
    final panMouse =
        e.kind == PointerDeviceKind.mouse &&
        ((e.buttons & kMiddleMouseButton != 0) || (_spaceDown && (e.buttons & kPrimaryMouseButton != 0)));
    if (touch || panMouse) _touches[e.pointer] = e.localPosition;

    // a second finger while the first was drawing: it was a pinch
    if (touch && _touches.length > 1 && _inkPointer != null && _drag != _Drag.view) {
      _abort();
    }
    final draws =
        _inkPointer == null &&
        !panMouse &&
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
          Added([
            Stroke(
              id: d.nextId,
              brush: _liveBrush,
              color: _activeColor(_liveBrush),
              size: setting.size,
              points: pts,
            ),
          ]),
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
    _lastPaper = p;
    _commit(PaperChanged(d.paper, p));
  }

  void _setTool(DrawTool t) {
    if (t == _tool) {
      // Tapping the active brush again toggles its color/size tray.
      if (t.brush != null) {
        tick();
        setState(() => _trayOpen = !_trayOpen);
      }
      return;
    }
    tick();
    if (t != DrawTool.lasso) _clearSelection();
    // the next drawing starts with the last brush (not the eraser or lasso)
    if (t.brush != null) _lastTool = t;
    setState(() {
      _tool = t;
      if (t.brush == null) _trayOpen = false;
    });
  }

  void _setInkColor(Brush brush, int color) {
    tick();
    setState(() => _setting[brush] = (color: color, size: _setting[brush]!.size));
  }

  void _setInkSize(Brush brush, double size) {
    tick();
    setState(() => _setting[brush] = (color: _setting[brush]!.color, size: size));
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
    final scheme = Theme.of(context).colorScheme;
    setState(() {
      _saving = true;
      _trayOpen = false;
    });
    try {
      final png = await exportDrawing(
        d,
        photo: _photo,
        photoBytes: _photoBytes,
        background: scheme.surface,
        onSurface: scheme.onSurface,
      );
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

  // ---- building ----------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final d = _d;
    final selecting = _selected.isNotEmpty;
    final markupLabel = _photo != null && (d?.isEmpty ?? true);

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
          const SingleActivator(LogicalKeyboardKey.digit0, control: true): () => _fit(notify: true),
          const SingleActivator(LogicalKeyboardKey.digit0, meta: true): () => _fit(notify: true),
          const SingleActivator(LogicalKeyboardKey.escape): () {
            if (_trayOpen) {
              setState(() => _trayOpen = false);
            } else if (selecting) {
              _clearSelection();
            } else {
              unawaited(close());
            }
          },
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
            backgroundColor: _photo == null ? scheme.surface : scheme.surfaceContainerLow,
            body: _body(theme, scheme, markupLabel: markupLabel),
          ),
        ),
      ),
    );
  }

  Widget _body(ThemeData theme, ColorScheme scheme, {required bool markupLabel}) {
    if (_error case final e?) {
      return Stack(
        children: [
          Center(
            child: Text(e, style: TextStyle(color: scheme.onSurfaceVariant)),
          ),
          _topChrome(theme, scheme, markupLabel: false),
        ],
      );
    }
    return LayoutBuilder(
      builder: (context, box) {
        _layout(box.biggest);
        final d = _d;
        if (d == null) return const Center(child: LoadingIndicator());
        final selecting = _selected.isNotEmpty && _drag != _Drag.move && _drag != _Drag.scale;
        final wide = box.maxWidth >= 680;
        final accent = _photo == null ? scheme.primary : selectionColor;
        final cursor = _spaceDown
            ? (_drag == _Drag.view ? SystemMouseCursors.grabbing : SystemMouseCursors.grab)
            : SystemMouseCursors.precise;

        return Stack(
          children: [
            Positioned.fill(
              child: Semantics(
                label: 'Drawing page',
                child: MouseRegion(
                  cursor: cursor,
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
                        painter: _PagePainter(this, scheme: scheme),
                        foregroundPainter: _OverlayPainter(this, scheme: scheme, accent: accent),
                        size: Size.infinite,
                      ),
                    ),
                  ),
                ),
              ),
            ),
            if (_saving) const Positioned.fill(child: Center(child: LoadingIndicator(contained: true))),
            _topChrome(theme, scheme, markupLabel: markupLabel),
            Positioned(
              left: 16,
              right: 16,
              bottom: 16 + MediaQuery.paddingOf(context).bottom,
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (!selecting && _tool.brush != null) _brushTray(theme, scheme, _tool.brush!),
                  Center(
                    child: AnimatedSwitcher(
                      duration: Durations.short4,
                      child: selecting ? _selectionBar() : _toolBar(scheme, wide: wide),
                    ),
                  ),
                ],
              ),
            ),
          ],
        );
      },
    );
  }

  /// Floating M3 Expressive top pills: left holds Done (and Mark up / zoom
  /// reset when relevant), right holds Undo, Redo, and Paper/More. The space
  /// between them passes pointers straight through to the canvas.
  Widget _topChrome(ThemeData theme, ColorScheme scheme, {required bool markupLabel}) {
    final d = _d;
    final zoomPct = _fitZoom > 0 ? (_zoom / _fitZoom * 100).round() : 100;
    return Positioned(
      top: 0,
      left: 0,
      right: 0,
      child: SafeArea(
        bottom: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(12, 8, 12, 0),
          child: Row(
            children: [
              _FloatingPill(
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    IconButton(
                      tooltip: 'Done',
                      icon: const Icon(Icons.arrow_back),
                      onPressed: _saving ? null : () => unawaited(close()),
                    ),
                    if (markupLabel)
                      Padding(
                        padding: const EdgeInsetsDirectional.only(end: 16),
                        child: Text(
                          'Mark up',
                          style: theme.textTheme.titleSmallEmphasized?.copyWith(color: scheme.onSurface),
                        ),
                      )
                    else if (!_fitted)
                      Padding(
                        padding: const EdgeInsetsDirectional.only(end: 6),
                        child: TextButton(
                          style: TextButton.styleFrom(
                            minimumSize: const Size(48, 40),
                            padding: const EdgeInsets.symmetric(horizontal: 10),
                            visualDensity: VisualDensity.compact,
                          ),
                          onPressed: () => _fit(notify: true),
                          child: Text(
                            '$zoomPct%',
                            style: theme.textTheme.labelMediumEmphasized?.copyWith(
                              color: scheme.primary,
                              fontFeatures: const [FontFeature.tabularFigures()],
                            ),
                          ),
                        ),
                      ),
                  ],
                ),
              ),
              const Spacer(),
              _FloatingPill(
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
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
                      onResetView: !_fitted ? () => _fit(notify: true) : null,
                      onClear: d == null || d.isEmpty ? null : _clearPage,
                      onDiscard: _discard,
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// Expandable brush style tray floating directly above the drawing toolbar:
  /// M3E connected size selector + curated ink swatches, animated on springs.
  Widget _brushTray(ThemeData theme, ColorScheme scheme, Brush brush) {
    final setting = _setting[brush]!;
    final activeColor = _activeColor(brush);
    final palette = _palette;
    final brushSizes = sizes[brush]!;
    return SpringValue(
      target: _trayOpen ? 1 : 0,
      spring: Springs.expressiveFastSpatial,
      builder: (context, s) => SpringValue(
        target: _trayOpen ? 1 : 0,
        spring: Springs.expressiveFastEffects,
        builder: (context, op) {
          final alpha = op.clamp(0.0, 1.0);
          if (alpha <= 0.01 && !_trayOpen) return const SizedBox.shrink();
          return Padding(
            padding: const EdgeInsets.only(bottom: 10),
            child: IgnorePointer(
              ignoring: !_trayOpen,
              child: Opacity(
                opacity: alpha,
                child: Transform.translate(
                  offset: Offset(0, (1 - s) * 14),
                  child: Transform.scale(
                    scale: (0.92 + 0.08 * s).clamp(0.85, 1.06),
                    alignment: Alignment.bottomCenter,
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 440),
                      child: Material(
                        color: scheme.surfaceContainer,
                        elevation: 3,
                        shadowColor: scheme.shadow,
                        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
                        clipBehavior: Clip.antiAlias,
                        child: Padding(
                          padding: const EdgeInsets.all(14),
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            spacing: 12,
                            children: [
                              _SizeGroup(
                                sizes: brushSizes,
                                selected: setting.size,
                                color: _displayColor(activeColor, scheme),
                                brush: brush,
                                onSelected: (v) => _setInkSize(brush, v),
                              ),
                              Wrap(
                                alignment: WrapAlignment.center,
                                spacing: 6,
                                runSpacing: 6,
                                children: [
                                  for (final c in palette)
                                    _Swatch(
                                      color: _displayColor(c, scheme),
                                      selected: c == activeColor,
                                      adaptive: c == autoInk,
                                      outline: scheme.outlineVariant,
                                      ring: scheme.primary,
                                      onTap: () => _setInkColor(brush, c),
                                    ),
                                ],
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          );
        },
      ),
    );
  }

  Widget _toolBar(ColorScheme scheme, {required bool wide}) {
    final brush = _tool.brush;
    final setting = brush == null ? null : _setting[brush]!;
    final activeColor = brush == null ? null : _activeColor(brush);
    final palette = _palette;
    // Quick inline swatches on wide/desktop screens: adaptive ink + 4 accents,
    // swapping the last slot if the user picked another color from the tray.
    final quickColors = [
      palette[0],
      0xFFE05252,
      0xFF3B82F6,
      0xFF2E9E52,
      0xFFF5C400,
    ];
    if (activeColor != null && !quickColors.contains(activeColor)) {
      quickColors[quickColors.length - 1] = activeColor;
    }

    return FloatingToolbar(
      key: const ValueKey('tools'),
      children: [
        for (final t in DrawTool.values)
          _ToolButton(
            tool: t,
            selected: t == _tool,
            inkColor: t.brush == null ? null : _displayColor(_activeColor(t.brush!), scheme),
            onPressed: () => _setTool(t),
          ),
        if (setting != null && activeColor != null) ...[
          SizedBox(height: 28, child: VerticalDivider(width: 10, color: scheme.outlineVariant)),
          if (wide) ...[
            for (final c in quickColors)
              _Swatch(
                color: _displayColor(c, scheme),
                size: 32,
                selected: c == activeColor,
                adaptive: c == autoInk,
                outline: scheme.outlineVariant,
                ring: scheme.primary,
                onTap: () => _setInkColor(brush!, c),
              ),
            const SizedBox(width: 2),
          ],
          IconButton(
            tooltip: _trayOpen ? 'Hide brush options' : 'Color and size',
            isSelected: _trayOpen,
            style: IconButton.styleFrom(
              backgroundColor: _trayOpen ? scheme.secondaryContainer : null,
              foregroundColor: _trayOpen ? scheme.onSecondaryContainer : null,
            ),
            onPressed: () {
              tick();
              setState(() => _trayOpen = !_trayOpen);
            },
            icon: _InkDot(
              color: _displayColor(activeColor, scheme),
              size: setting.size,
              brush: brush!,
              outline: scheme.outline,
            ),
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

/// Compact M3 Expressive floating pill container for top canvas controls.
class _FloatingPill extends StatelessWidget {
  const _FloatingPill({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Material(
      color: scheme.surfaceContainer,
      elevation: 2,
      shadowColor: scheme.shadow,
      shape: const StadiumBorder(),
      clipBehavior: Clip.antiAlias,
      child: SizedBox(
        height: 48,
        child: Padding(padding: const EdgeInsets.symmetric(horizontal: 4), child: child),
      ),
    );
  }
}

/// A tool button in the floating drawing toolbar: shows its Material Symbol
/// and, for brushes, a subtle ink color indicator bar underneath.
class _ToolButton extends StatelessWidget {
  const _ToolButton({required this.tool, required this.selected, required this.onPressed, this.inkColor});
  final DrawTool tool;
  final bool selected;
  final Color? inkColor;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return IconButton(
      tooltip: tool.label,
      isSelected: selected,
      style: IconButton.styleFrom(
        backgroundColor: selected ? scheme.secondaryContainer : null,
        foregroundColor: selected ? scheme.onSecondaryContainer : null,
      ),
      onPressed: onPressed,
      icon: Stack(
        clipBehavior: Clip.none,
        alignment: Alignment.center,
        children: [
          SymbolIcon(selected ? tool.selectedIcon : tool.icon),
          if (inkColor case final ink?)
            Positioned(
              bottom: -5,
              child: Container(
                width: selected ? 14 : 8,
                height: 3,
                decoration: BoxDecoration(
                  color: tool == DrawTool.highlighter ? ink.withValues(alpha: 0.7) : ink,
                  borderRadius: BorderRadius.circular(2),
                  border: Border.all(color: scheme.outlineVariant.withValues(alpha: 0.5), width: 0.5),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// M3 Expressive connected pill selector for brush stroke widths.
class _SizeGroup extends StatelessWidget {
  const _SizeGroup({
    required this.sizes,
    required this.selected,
    required this.color,
    required this.brush,
    required this.onSelected,
  });
  final List<double> sizes;
  final double selected;
  final Color color;
  final Brush brush;
  final ValueChanged<double> onSelected;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final dotColor = brush == Brush.highlighter ? color.withValues(alpha: 0.65) : color;
    return Row(
      mainAxisSize: MainAxisSize.min,
      spacing: 2,
      children: [
        for (final (i, size) in sizes.indexed)
          _SizeSegment(
            index: i,
            first: i == 0,
            last: i == sizes.length - 1,
            selected: size == selected,
            dotDiameter: 5.0 + i * 3.8,
            dotColor: dotColor,
            outline: scheme.outlineVariant,
            onTap: () => onSelected(size),
          ),
      ],
    );
  }
}

class _SizeSegment extends StatefulWidget {
  const _SizeSegment({
    required this.index,
    required this.first,
    required this.last,
    required this.selected,
    required this.dotDiameter,
    required this.dotColor,
    required this.outline,
    required this.onTap,
  });
  final int index;
  final bool first;
  final bool last;
  final bool selected;
  final double dotDiameter;
  final Color dotColor;
  final Color outline;
  final VoidCallback onTap;

  @override
  State<_SizeSegment> createState() => _SizeSegmentState();
}

class _SizeSegmentState extends State<_SizeSegment> {
  bool _pressed = false;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final on = widget.selected;
    const outer = 20.0;
    final targetInner = on ? outer : (_pressed ? 4.0 : 8.0);
    return Semantics(
      button: true,
      selected: on,
      label: 'Size ${widget.index + 1}',
      child: SpringValue(
        target: targetInner,
        spring: Springs.expressiveFastSpatial,
        builder: (context, inner) {
          final r = Radius.circular(inner.clamp(0.0, outer));
          const end = Radius.circular(outer);
          final shape = RoundedRectangleBorder(
            borderRadius: BorderRadiusDirectional.horizontal(
              start: on || widget.first ? end : r,
              end: on || widget.last ? end : r,
            ).resolve(Directionality.of(context)),
          );
          return SpringValue(
            target: on ? 1 : 0,
            spring: Springs.expressiveFastEffects,
            builder: (context, t) => Container(
              width: 48,
              height: 40,
              decoration: ShapeDecoration(
                color: Color.lerp(scheme.surfaceContainerHigh, scheme.secondaryContainer, t.clamp(0.0, 1.0)),
                shape: shape,
              ),
              clipBehavior: Clip.antiAlias,
              child: Material(
                type: MaterialType.transparency,
                child: InkWell(
                  onTap: widget.onTap,
                  onHighlightChanged: (v) {
                    if (v != _pressed) setState(() => _pressed = v);
                  },
                  child: Center(
                    child: Container(
                      width: widget.dotDiameter,
                      height: widget.dotDiameter,
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        color: widget.dotColor,
                        border: Border.all(color: widget.outline.withValues(alpha: 0.45), width: 0.75),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          );
        },
      ),
    );
  }
}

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
      lineWidth: (1.1 / s._zoom).clamp(0.7, 2.0),
      dotRadius: screenDot / s._zoom,
    );
    canvas
      ..drawPicture(_strokesPicture(d))
      ..restore();

    // When zoomed out below the fitted view, hint the saved page boundary softly.
    if (!s._fitted && s._zoom < s._fitZoom * 0.92) {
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

class _Swatch extends StatelessWidget {
  const _Swatch({
    required this.color,
    required this.selected,
    required this.outline,
    required this.ring,
    required this.onTap,
    this.adaptive = false,
    this.size = 36,
  });
  final Color color;
  final bool selected;
  final bool adaptive;
  final Color outline, ring;
  final VoidCallback onTap;
  final double size;

  @override
  Widget build(BuildContext context) => Semantics(
    button: true,
    selected: selected,
    label: adaptive ? 'Adaptive ink' : 'Ink color',
    child: InkResponse(
      onTap: onTap,
      radius: size * 0.65,
      child: SpringValue(
        target: selected ? 1 : 0,
        spring: Springs.expressiveFastSpatial,
        builder: (context, t) => Container(
          width: size,
          height: size,
          padding: EdgeInsets.all(2.5 * t.clamp(0.0, 1.2) + 1.5),
          decoration: BoxDecoration(
            shape: BoxShape.circle,
            border: Border.all(color: selected ? ring : Colors.transparent, width: 2),
          ),
          child: Container(
            decoration: BoxDecoration(
              color: color,
              shape: BoxShape.circle,
              border: Border.all(color: outline.withValues(alpha: 0.7)),
            ),
            child: selected
                ? Icon(
                    Icons.check,
                    size: size * 0.44,
                    color: ThemeData.estimateBrightnessForColor(color) == Brightness.dark ? Colors.white : Colors.black,
                  )
                : null,
          ),
        ),
      ),
    ),
  );
}

/// The overflow menu: the paper, resetting view, clearing the page, and
/// leaving without saving.
class _MoreMenu extends StatelessWidget {
  const _MoreMenu({
    required this.paper,
    required this.onPaper,
    required this.onResetView,
    required this.onClear,
    required this.onDiscard,
  });
  final Paper? paper;
  final ValueChanged<Paper>? onPaper;
  final VoidCallback? onResetView;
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
            if (onResetView != null)
              SegmentedMenuItem(icon: Icons.fit_screen_outlined, label: 'Reset view', onPressed: onResetView),
            if (onClear != null)
              SegmentedMenuItem(icon: Icons.layers_clear_outlined, label: 'Clear page', onPressed: onClear!),
            SegmentedMenuItem(icon: Icons.delete_outline, label: 'Discard changes', onPressed: onDiscard),
          ],
        ],
      ),
    ],
  );
}
