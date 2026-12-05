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

part 'editor_chrome.dart';
part 'editor_painters.dart';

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
  EdgeInsets _chromePadding = const EdgeInsets.fromLTRB(16, 68, 16, 92);
  VoidCallback? _clearSnackbar;
  late final AppLifecycleListener _lifecycle;

  Drawing? get drawing => _d;
  History get history => _history;

  @override
  void initState() {
    super.initState();
    _clearSnackbar = pushSnackbarClearance(88);
    _lifecycle = AppLifecycleListener(
      onInactive: _resetSpace,
      onHide: _resetSpace,
      onPause: _resetSpace,
    );
    HardwareKeyboard.instance.addHandler(_onSpaceKey);
    unawaited(_load());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final safe = MediaQuery.paddingOf(context);
    final next = EdgeInsets.fromLTRB(16, safe.top + 68, 16, safe.bottom + 92);
    if (next != _chromePadding) {
      _chromePadding = next;
      if (_fitted && _photo != null) _fit();
    }
  }

  @override
  void dispose() {
    _clearSnackbar?.call();
    _clearSnackbar = null;
    _lifecycle.dispose();
    HardwareKeyboard.instance.removeHandler(_onSpaceKey);
    _viewTick.dispose();
    _inkTick.dispose();
    _photo?.dispose();
    _picture?.dispose();
    super.dispose();
  }

  void _resetSpace() {
    if (_spaceDown && mounted) setState(() => _spaceDown = false);
  }

  bool _onSpaceKey(KeyEvent e) {
    if (e.logicalKey != LogicalKeyboardKey.space || !mounted) return false;
    if (!(ModalRoute.of(context)?.isCurrent ?? false)) {
      _resetSpace();
      return false;
    }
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
        _fit();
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
      // Photos sit centered cleanly between the floating top pills and the
      // bottom toolbar so no edge opens hidden underneath chrome.
      final pad = _chromePadding;
      final availW = math.max(1.0, _viewSize.width - pad.horizontal);
      final availH = math.max(1.0, _viewSize.height - pad.vertical);
      _zoom = _fitZoom = math.min(availW / d.width, availH / d.height);
      _pan = Offset(
        pad.left + (availW - d.width * _zoom) / 2,
        pad.top + (availH - d.height * _zoom) / 2,
      );
    } else {
      // Surface drawings always span 100% of the viewport width edge-to-edge:
      // taller pages scroll down, shorter ones center vertically with the
      // dot grid continuing seamlessly above and below.
      _zoom = _fitZoom = _viewSize.width / d.width;
      _pan = Offset(0, math.max(0, (_viewSize.height - d.height * _zoom) / 2));
    }
    _fitted = true;
    if (notify) {
      setState(() => _trayOpen = false);
      _viewTick.value++;
    }
  }

  double get _minZoom {
    final d = _d;
    if (d == null) return 0.1;
    // Floor relative to pageWidth so very tall drawings never zoom out so far
    // that paper rules explode in density.
    return math.max(
      0.15 * (_viewSize.width / pageWidth),
      0.4 * math.min(_viewSize.width / d.width, _viewSize.height / d.height),
    );
  }

  double get _maxZoom => 8 * (_viewSize.width / pageWidth);

  double _clampZoom(double z) => z.clamp(_minZoom, math.max(_minZoom, _maxZoom));

  void _setView(double zoom, Offset pan) {
    final d = _d;
    if (d == null) return;
    final wasFitted = _fitted;
    _zoom = _clampZoom(zoom);
    // Keep some of the page in view whatever the pan, with enough vertical
    // slack to pull photo edges clear of the bottom toolbar / brush tray.
    final w = d.width * _zoom, h = d.height * _zoom;
    final slackX = _photo == null ? math.max(160.0, _viewSize.width * 0.25) : 96.0;
    final slackY = _photo == null ? math.max(160.0, _viewSize.height * 0.25) : math.max(120.0, _chromePadding.bottom + 56.0);
    double keep(double v, double extent, double view, double slack) => extent + 2 * slack <= view
        ? v.clamp(slack, math.max(slack, view - extent - slack))
        : v.clamp(math.min(view - extent - slack, slack), math.max(view - extent - slack, slack));
    _pan = Offset(keep(pan.dx, w, _viewSize.width, slackX), keep(pan.dy, h, _viewSize.height, slackY));
    _fitted = false;
    _viewTick.value++;
    if (wasFitted) setState(() {});
  }

  void _zoomAround(Offset focal, double factor) {
    final z = _clampZoom(_zoom * factor);
    _setView(z, focal - (focal - _pan) * (z / _zoom));
  }

  Offset _toPage(Offset screen) => (screen - _pan) / _zoom;

  /// Clamps surface ink points inside the page bounds horizontally and below
  /// `y = 0` so strokes on cross-device viewports are never silently clipped
  /// on export (the page still grows downward via [_grow]).
  Offset _clampInk(Offset p) {
    final d = _d;
    if (d == null || _photo != null) return p;
    return Offset(p.dx.clamp(0.0, d.width), p.dy.clamp(0.0, 20000.0));
  }

  /// Where a point on the page is on screen, within the canvas.
  @visibleForTesting
  Offset toScreen(Offset page) => page * _zoom + _pan;

  // ---- pointers --------------------------------------------------------------

  bool _stylus(PointerEvent e) => e.kind == PointerDeviceKind.stylus || e.kind == PointerDeviceKind.invertedStylus;

  void _down(PointerDownEvent e) {
    if (_d == null || _saving) return;
    // A tap outside the brush tray dismisses it without leaving a stray dot.
    if (_trayOpen) {
      setState(() => _trayOpen = false);
      return;
    }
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
        final delta = keys.isShiftPressed && e.scrollDelta.dx == 0
            ? Offset(e.scrollDelta.dy, 0)
            : e.scrollDelta;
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
        final ip = _clampInk(p);
        _live = [PointVector(ip.dx, ip.dy, _pressure(e))];
    }
    _inkTick.value++;
  }

  void _extend(PointerMoveEvent e) {
    final p = _toPage(e.localPosition);
    switch (_drag) {
      case _Drag.ink:
        final live = _live!;
        final ip = _clampInk(p);
        // closer than half a screen pixel adds nothing but weight
        if ((live.last - ip).distance * _zoom < 0.5) return;
        live.add(PointVector(ip.dx, ip.dy, _pressure(e) ?? (live.first.pressure == null ? null : 0.5)));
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
      _trayOpen = false;
      _selected = const {};
      if (_history.undo(_d!)) _version++;
    });
    _viewTick.value++;
  }

  void _redo() {
    if (_d == null) return;
    setState(() {
      _trayOpen = false;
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
            const SingleActivator(LogicalKeyboardKey.keyD, meta: true): _duplicateSelected,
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
            child: Padding(
              padding: const EdgeInsets.all(24),
              child: Text(e, textAlign: TextAlign.center, style: TextStyle(color: scheme.onSurfaceVariant)),
            ),
          ),
          _topChrome(theme, scheme, markupLabel: false, showActions: false),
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
                    child: FittedBox(
                      fit: BoxFit.scaleDown,
                      child: AnimatedSwitcher(
                        duration: Durations.short4,
                        child: selecting ? _selectionBar() : _toolBar(scheme, wide: wide),
                      ),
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
  Widget _topChrome(ThemeData theme, ColorScheme scheme, {required bool markupLabel, bool showActions = true}) {
    final d = _d;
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
                    if (markupLabel && _fitted)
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
                        child: ValueListenableBuilder<int>(
                          valueListenable: _viewTick,
                          builder: (_, _, _) {
                            final zoomPct = _fitZoom > 0 ? (_zoom / _fitZoom * 100).round() : 100;
                            return TextButton(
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
                            );
                          },
                        ),
                      ),
                  ],
                ),
              ),
              const Spacer(),
              if (showActions)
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
                        onOpen: () {
                          if (_trayOpen) setState(() => _trayOpen = false);
                        },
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

