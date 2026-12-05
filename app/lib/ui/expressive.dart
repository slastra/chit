/// Material 3 Expressive components material_ui does not ship yet, built to
/// Compose's tokens (androidx material3/tokens):
///
/// - the loading indicator, and pull to refresh with it
/// - the wavy linear progress indicator, and the wavy seek track
/// - the connected button group (which replaces the segmented button)
/// - the docked and floating toolbars (which replace the bottom app bar)
/// - the segmented list and the segmented menu
library;

import 'dart:async';
import 'dart:math' as math;
import 'dart:ui' show PointerDeviceKind, lerpDouble;

import 'package:flutter/physics.dart';
import 'package:material_ui/material_ui.dart';

import 'haptics.dart';
import 'theme.dart';

/// Sideways scrolling a mouse can drag, without a scrollbar: for rows and
/// carousels, which a wheel alone cannot reach along.
ScrollBehavior anyPointerScroll(BuildContext context) =>
    ScrollConfiguration.of(context).copyWith(dragDevices: {...PointerDeviceKind.values}, scrollbars: false);

/// Animates a value toward [target] on a Material motion spring, and builds
/// with the current value (which overshoots, for the Expressive springs).
/// With reduced motion it jumps.
class SpringValue extends StatefulWidget {
  const SpringValue({super.key, required this.target, required this.spring, required this.builder});
  final double target;
  final SpringDescription spring;
  final Widget Function(BuildContext context, double value) builder;

  @override
  State<SpringValue> createState() => _SpringValueState();
}

class _SpringValueState extends State<SpringValue> with SingleTickerProviderStateMixin {
  late final _c = AnimationController.unbounded(vsync: this, value: widget.target)..addListener(() => setState(() {}));

  @override
  void didUpdateWidget(SpringValue old) {
    super.didUpdateWidget(old);
    if (old.target == widget.target) return;
    if (MediaQuery.disableAnimationsOf(context)) {
      _c.value = widget.target;
    } else {
      _c.animateWith(SpringSimulation(widget.spring, _c.value, widget.target, _c.velocity));
    }
  }

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.builder(context, _c.value);
}

// ---- loading indicator -------------------------------------------------------

/// Material's loading indicator, for waits of a few seconds (it replaces
/// most indeterminate circular indicators): a shape that turns as it morphs
/// through a set of Material shapes on Compose's bouncy morph spring.
/// LoadingIndicatorTokens: a 38dp shape in a 48dp box, in primary;
/// [contained] sets it on a primary container circle in on primary container.
/// [size] scales the whole thing. With [progress] set (pull-to-refresh drag),
/// it turns and morphs with the pull instead of spinning freely.
class LoadingIndicator extends StatefulWidget {
  const LoadingIndicator({super.key, this.size = 48, this.contained = false, this.progress});
  final double size;
  final bool contained;
  final double? progress;

  @override
  State<LoadingIndicator> createState() => _LoadingIndicatorState();
}

class _LoadingIndicatorState extends State<LoadingIndicator> with SingleTickerProviderStateMixin {
  // Compose's sequence
  static final _shapes = [
    MaterialShapes.softBurst,
    MaterialShapes.cookie9Sided,
    MaterialShapes.pentagon,
    MaterialShapes.pill,
    MaterialShapes.sunny,
    MaterialShapes.cookie4Sided,
    MaterialShapes.oval,
  ].map((s) => MaterialShapeBorder(shape: s)).toList();

  static const _perShape = Duration(milliseconds: 650);

  // Compose's LoadingIndicator morph spring: dampingRatio 0.6, stiffness 200,
  // giving each polygon morph a crisp overshoot pop before settling.
  static final _morph = SpringSimulation(
    SpringDescription.withDampingRatio(mass: 1.0, stiffness: 200.0, ratio: 0.6),
    0,
    1,
    0,
  );

  late final _ctl = AnimationController(vsync: this, duration: _perShape * _shapes.length);

  @override
  void initState() {
    super.initState();
    if (widget.progress == null) _ctl.repeat();
  }

  @override
  void didUpdateWidget(LoadingIndicator old) {
    super.didUpdateWidget(old);
    if (widget.progress == null && !_ctl.isAnimating) {
      _ctl.repeat();
    } else if (widget.progress != null && _ctl.isAnimating) {
      _ctl.stop();
    }
  }

  @override
  void dispose() {
    _ctl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final color = widget.contained ? scheme.onPrimaryContainer : scheme.primary;
    final progress = widget.progress;
    final Widget shape;
    if (progress != null) {
      final p = progress.clamp(0.0, 1.0);
      shape = Transform.rotate(
        angle: progress * math.pi * 0.75,
        child: DecoratedBox(
          decoration: ShapeDecoration(
            color: color,
            shape: ShapeBorder.lerp(_shapes[0], _shapes[1], p)!,
          ),
        ),
      );
    } else {
      final still = MediaQuery.disableAnimationsOf(context);
      shape = AnimatedBuilder(
        animation: _ctl,
        builder: (context, _) {
          final at = _ctl.value * _shapes.length;
          final i = at.floor() % _shapes.length;
          final u = at - at.floor();
          // each morph springs with overshoot, landing cleanly on 1.0 at the seam;
          // under reduced motion, ease smoothly without bounce
          final f = still
              ? Curves.easeInOut.transform(u)
              : (() {
                  final raw = _morph.x(u * 0.65);
                  return u > 0.92 ? lerpDouble(raw, 1.0, (u - 0.92) / 0.08)! : raw;
                })();
          return Transform.rotate(
            angle: (i + u) * math.pi / 2,
            child: DecoratedBox(
              decoration: ShapeDecoration(
                color: color,
                shape: ShapeBorder.lerp(_shapes[i], _shapes[(i + 1) % _shapes.length], f)!,
              ),
            ),
          );
        },
      );
    }
    return Semantics(
      label: 'Loading',
      child: SizedBox.square(
        dimension: widget.size,
        child: DecoratedBox(
          decoration: BoxDecoration(shape: BoxShape.circle, color: widget.contained ? scheme.primaryContainer : null),
          child: Center(
            child: SizedBox.square(dimension: widget.size * 38 / 48, child: shape),
          ),
        ),
      ),
    );
  }
}

// ---- wavy progress -----------------------------------------------------------

/// The loading indicator for a wait that may be over at once (a file
/// already on the device): nothing for its first quarter second, then
/// fading in, so a quick wait shows no flash of it.
class SoonLoadingIndicator extends StatefulWidget {
  const SoonLoadingIndicator({super.key, this.size = 48, this.contained = false});
  final double size;
  final bool contained;

  @override
  State<SoonLoadingIndicator> createState() => _SoonLoadingIndicatorState();
}

class _SoonLoadingIndicatorState extends State<SoonLoadingIndicator> {
  bool _shown = false;
  late final Timer _soon;

  @override
  void initState() {
    super.initState();
    _soon = Timer(const Duration(milliseconds: 250), () => setState(() => _shown = true));
  }

  @override
  void dispose() {
    _soon.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AnimatedOpacity(
    opacity: _shown ? 1 : 0,
    duration: Durations.short4,
    child: LoadingIndicator(size: widget.size, contained: widget.contained),
  );
}

/// How a control trades places with another (a play button with a loading
/// indicator, an upload's ring with its check): fading, and growing from
/// 80% on the way in. For an [AnimatedSwitcher].
Widget popIn(Widget child, Animation<double> animation) => FadeTransition(
  opacity: animation,
  child: ScaleTransition(
    scale: Tween(begin: 0.8, end: 1.0).animate(CurvedAnimation(parent: animation, curve: Easing.emphasizedDecelerate)),
    child: child,
  ),
);

/// Expressive's wave: 3dp either side of the line, a crest every 40dp.
const waveAmplitude = 3.0;
const waveLength = 40.0;

/// The wave from [from] to [to] along the line at [mid], [amp] high, moved
/// along by [phase] wavelengths, easing to the line in its last 12dp at
/// either end (so it meets a gap or a cap without a step).
Path wavePath(double from, double to, double mid, double amp, double phase) {
  double y(double x) {
    final ends = math.min(1.0, math.min(x - from, to - x) / 12);
    return mid + amp * ends * math.sin((x / waveLength - phase) * 2 * math.pi);
  }

  final path = Path()..moveTo(from, y(from));
  for (var x = from + 1; x < to; x += 1) {
    path.lineTo(x, y(x));
  }
  return path..lineTo(to, y(to));
}

/// Material's wavy linear progress indicator: the done part a wave (3dp
/// amplitude, 40dp wavelength, 4dp thick), a 4dp gap, then the flat track,
/// with the stop dot at its end. The wave travels while [moving] (something
/// is playing, working) and flattens near the ends, where there is no room
/// for it. With no [value] it is indeterminate: a length of wave crossing
/// the track, over and over.
class WavyProgress extends StatefulWidget {
  const WavyProgress({super.key, required this.value, this.moving = true});
  final double? value;
  final bool moving;

  @override
  State<WavyProgress> createState() => _WavyProgressState();
}

class _WavyProgressState extends State<WavyProgress> with SingleTickerProviderStateMixin {
  // two wavelengths in a turn; the indeterminate length crosses once
  late final _ctl = AnimationController(vsync: this, duration: const Duration(seconds: 2));
  bool _still = false;

  bool get _moving => !_still && (widget.moving || widget.value == null);

  void _sync() {
    if (_moving && !_ctl.isAnimating) {
      _ctl.repeat();
    } else if (!_moving && _ctl.isAnimating) {
      _ctl.stop();
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _still = MediaQuery.disableAnimationsOf(context);
    _sync();
  }

  @override
  void didUpdateWidget(WavyProgress old) {
    super.didUpdateWidget(old);
    _sync();
  }

  @override
  void dispose() {
    _ctl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final value = widget.value;
    return Semantics(
      label: value == null ? 'Loading' : null,
      value: value == null ? null : '${(value * 100).round()}%',
      child: SizedBox(
        height: 10, // the track's 4dp and the wave's 3dp either side
        // the controller repaints the painter alone, no rebuild a frame
        child: CustomPaint(
          painter: _WavePainter(
            value: value?.clamp(0.0, 1.0),
            turn: _ctl,
            color: scheme.primary,
            track: scheme.secondaryContainer,
            rtl: Directionality.of(context) == TextDirection.rtl,
            flat: _still,
          ),
        ),
      ),
    );
  }
}

class _WavePainter extends CustomPainter {
  _WavePainter({
    required this.value,
    required this.turn,
    required this.color,
    required this.track,
    required this.rtl,
    this.flat = false,
  }) : super(repaint: turn);
  final double? value;
  final Animation<double> turn;
  final Color color;
  final Color track;
  final bool rtl;
  final bool flat;

  static const _thickness = 4.0;
  static const _gap = 4.0;

  @override
  void paint(Canvas canvas, Size size) {
    if (rtl) {
      canvas.translate(size.width, 0);
      canvas.scale(-1, 1);
    }
    final mid = size.height / 2;
    const r = _thickness / 2;
    final stroke = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = _thickness
      ..strokeCap = StrokeCap.round;
    final at = turn.value;
    final phase = at * 2;

    void line(double from, double to, [Color? c]) {
      if (to > from) canvas.drawLine(Offset(from, mid), Offset(to, mid), stroke..color = c ?? track);
    }

    // a wave from [from] to [to], easing to the center line at its ends
    void wave(double from, double to, double amp) {
      if (to <= from) return;
      if (flat || amp <= 0) {
        line(from, to, color);
      } else {
        canvas.drawPath(wavePath(from, to, mid, amp, phase), stroke..color = color);
      }
    }

    final value = this.value;
    if (value == null) {
      // a third of the track's length, in from the start and out the end
      final length = size.width / 3;
      final head = flat ? size.width * 2 / 3 : (size.width + length) * Curves.easeInOut.transform(at);
      final from = math.max(r, head - length), to = math.min(size.width - r, head);
      line(r, from - _gap - r);
      wave(from, to, waveAmplitude);
      line(to + _gap + r, size.width - r);
      return;
    }
    final end = size.width * value;
    // the track, after the gap, with its stop dot
    line(end + (value > 0 ? _gap + r : r), size.width - r);
    canvas.drawCircle(Offset(size.width - r, mid), r, Paint()..color = color);
    // the wave: full between 10% and 95%, flat towards either end
    final amp = waveAmplitude * (value < 0.1 ? value / 0.1 : (value > 0.95 ? (1 - value) / 0.05 : 1.0));
    wave(r, end - r, amp);
  }

  @override
  bool shouldRepaint(_WavePainter old) =>
      old.value != value ||
      old.turn != turn ||
      old.color != color ||
      old.track != track ||
      old.rtl != rtl ||
      old.flat != flat;
}

// ---- connected button group --------------------------------------------------

/// Material's connected button group, one choice of several (it replaces
/// the segmented button). ConnectedButtonGroupSmallTokens: 40dp tall, 2dp
/// apart, fully round at the group's ends and 8dp at the inner corners
/// (tightening to 4dp while pressed); the selected one goes fully round,
/// in primary, on the fast spatial and effects springs.
class ConnectedButtonGroup<T> extends StatelessWidget {
  const ConnectedButtonGroup({
    super.key,
    required this.values,
    required this.selected,
    required this.label,
    required this.onSelected,
    this.tooltip,
  });
  final List<T> values;
  final T selected;
  final String Function(T value) label;
  final ValueChanged<T> onSelected;
  final String Function(T value)? tooltip;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    spacing: 2,
    children: [
      for (final (i, v) in values.indexed)
        _ConnectedSegment(
          first: i == 0,
          last: i == values.length - 1,
          selected: v == selected,
          label: label(v),
          tooltip: tooltip?.call(v),
          onTap: () => onSelected(v),
        ),
    ],
  );
}

class _ConnectedSegment extends StatefulWidget {
  const _ConnectedSegment({
    required this.first,
    required this.last,
    required this.selected,
    required this.label,
    required this.onTap,
    this.tooltip,
  });
  final bool first;
  final bool last;
  final bool selected;
  final String label;
  final String? tooltip;
  final VoidCallback onTap;

  @override
  State<_ConnectedSegment> createState() => _ConnectedSegmentState();
}

class _ConnectedSegmentState extends State<_ConnectedSegment> {
  bool _pressed = false;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final on = widget.selected;
    const outer = 20.0;
    final targetInner = on ? outer : (_pressed ? 4.0 : 8.0);
    final button = Semantics(
      button: true,
      selected: on,
      inMutuallyExclusiveGroup: true,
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
            builder: (context, t) {
              final f = t.clamp(0.0, 1.0);
              final bg = Color.lerp(scheme.surfaceContainer, scheme.primary, f)!;
              final fg = Color.lerp(scheme.onSurfaceVariant, scheme.onPrimary, f)!;
              return Container(
                height: 40,
                constraints: const BoxConstraints(minWidth: 48),
                decoration: ShapeDecoration(color: bg, shape: shape),
                clipBehavior: Clip.antiAlias,
                child: Material(
                  type: MaterialType.transparency,
                  child: InkWell(
                    onTap: on ? null : widget.onTap,
                    onHighlightChanged: (v) {
                      if (v != _pressed) setState(() => _pressed = v);
                    },
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 16),
                      child: Center(
                        widthFactor: 1,
                        child: Text(
                          widget.label,
                          style: (on ? theme.textTheme.labelLargeEmphasized : theme.textTheme.labelLarge)?.copyWith(
                            color: fg,
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              );
            },
          );
        },
      ),
    );
    return widget.tooltip == null ? button : Tooltip(message: widget.tooltip!, child: button);
  }
}

// ---- docked toolbar ----------------------------------------------------------

/// Material's docked toolbar, along the foot of a page (it replaces the
/// bottom app bar). DockedToolbarTokens: 64dp tall, 16dp at either end, on
/// surface container, square, no elevation. [color] overrides the
/// container (a toolbar inside a pane or dialog sits on its own).
class DockedToolbar extends StatelessWidget {
  const DockedToolbar({super.key, required this.children, this.color});
  final List<Widget> children;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Material(
      color: color ?? scheme.surfaceContainer,
      child: SafeArea(
        top: false,
        child: IconTheme.merge(
          data: IconThemeData(color: scheme.onSurfaceVariant),
          child: SizedBox(
            height: 64,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              child: Row(children: children),
            ),
          ),
        ),
      ),
    );
  }
}

// ---- floating toolbar ----------------------------------------------------------

/// Material's floating toolbar: actions for what is on the page, afloat
/// over its foot. FloatingToolbarTokens: 64dp tall and fully round, 8dp
/// inside its ends, 4dp between items, 16dp clear of the window's edges
/// (the caller's to keep), at elevation level 3. Standard is on surface
/// container; [vibrant], for a mode that wants notice (a selection), is on
/// primary container.
class FloatingToolbar extends StatelessWidget {
  const FloatingToolbar({super.key, required this.children, this.vibrant = false});
  final List<Widget> children;
  final bool vibrant;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final ink = vibrant ? scheme.onPrimaryContainer : scheme.onSurfaceVariant;
    final buttonStyle = ButtonStyle(
      foregroundColor: WidgetStateProperty.resolveWith((s) {
        if (s.contains(WidgetState.disabled)) return ink.withValues(alpha: 0.38);
        if (vibrant && s.contains(WidgetState.selected)) return scheme.onPrimary;
        return ink;
      }),
      backgroundColor: vibrant
          ? WidgetStateProperty.resolveWith((s) => s.contains(WidgetState.selected) ? scheme.primary : null)
          : null,
    );
    return Material(
      color: vibrant ? scheme.primaryContainer : scheme.surfaceContainer,
      elevation: 3,
      shadowColor: scheme.shadow,
      shape: const StadiumBorder(),
      clipBehavior: Clip.antiAlias,
      child: IconButtonTheme(
        data: IconButtonThemeData(style: buttonStyle),
        child: DefaultTextStyle.merge(
          style: theme.textTheme.titleMedium?.copyWith(color: vibrant ? scheme.onPrimaryContainer : scheme.onSurface),
          child: SizedBox(
            height: 64,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 8),
              child: Row(mainAxisSize: MainAxisSize.min, spacing: 4, children: children),
            ),
          ),
        ),
      ),
    );
  }
}

// ---- wavy seek track -----------------------------------------------------------

/// A slider track for playback: what has played is the wavy line of
/// Material's wavy progress indicator (3dp amplitude, 40dp wavelength, 4dp
/// thick), what is left a flat one with the stop dot at its end, a gap
/// either side of the handle. [phase] (0 to 1) moves the wave along;
/// [swell] (0 to 1) is how much of its amplitude it has, so it can settle
/// flat when playback pauses or the handle is dragged.
class WavyTrackShape extends SliderTrackShape with BaseSliderTrackShape {
  const WavyTrackShape({required this.phase, required this.swell});
  final double phase;
  final double swell;

  @override
  void paint(
    PaintingContext context,
    Offset offset, {
    required RenderBox parentBox,
    required SliderThemeData sliderTheme,
    required Animation<double> enableAnimation,
    required TextDirection textDirection,
    required Offset thumbCenter,
    Offset? secondaryOffset,
    bool isDiscrete = false,
    bool isEnabled = false,
  }) {
    final rect = getPreferredRect(
      parentBox: parentBox,
      offset: offset,
      sliderTheme: sliderTheme,
      isEnabled: isEnabled,
      isDiscrete: isDiscrete,
    );
    if (rect.height <= 0) return;
    final active = ColorTween(
      begin: sliderTheme.disabledActiveTrackColor,
      end: sliderTheme.activeTrackColor,
    ).evaluate(enableAnimation)!;
    final inactive = ColorTween(
      begin: sliderTheme.disabledInactiveTrackColor,
      end: sliderTheme.inactiveTrackColor,
    ).evaluate(enableAnimation)!;
    final canvas = context.canvas;
    final r = rect.height / 2;
    final mid = rect.center.dy;
    final gap = sliderTheme.trackGap ?? 6;
    final stroke = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = rect.height
      ..strokeCap = StrokeCap.round;
    canvas.save();
    if (textDirection == TextDirection.rtl) {
      // drawn left to right, mirrored about the track
      canvas
        ..translate(rect.left + rect.right, 0)
        ..scale(-1, 1);
    }
    final thumb = textDirection == TextDirection.rtl ? rect.left + rect.right - thumbCenter.dx : thumbCenter.dx;
    // played: the wave, easing to the center line at either end
    final from = rect.left + r, to = thumb - gap - r;
    if (to > from) canvas.drawPath(wavePath(from, to, mid, waveAmplitude * swell, phase), stroke..color = active);
    // to come: the flat line, and the stop dot at its end
    final rest = thumb + gap + r, end = rect.right - r;
    if (end > rest) canvas.drawLine(Offset(rest, mid), Offset(end, mid), stroke..color = inactive);
    canvas
      ..drawCircle(Offset(end, mid), r, Paint()..color = active)
      ..restore();
  }
}

// ---- pull to refresh -----------------------------------------------------------

/// Pull to refresh, Expressive's way: the contained loading indicator tracks
/// the pull (turning and morphing as the list is pulled), springs into place
/// when released, and morphs continuously while [onRefresh] runs.
class PullToRefresh extends StatefulWidget {
  const PullToRefresh({super.key, required this.onRefresh, required this.child});
  final RefreshCallback onRefresh;
  final Widget child;

  @override
  State<PullToRefresh> createState() => _PullToRefreshState();
}

class _PullToRefreshState extends State<PullToRefresh> {
  RefreshIndicatorStatus? _status;
  double _pull = 0;

  static const _threshold = 96.0;
  static const _maxPull = 144.0;

  bool _onScroll(ScrollNotification n) {
    if (n.depth != 0 || n.metrics.axis != Axis.vertical) return false;
    final dragging = _status == RefreshIndicatorStatus.drag || _status == RefreshIndicatorStatus.armed;
    if (!dragging) return false;
    if (n is OverscrollNotification && n.overscroll < 0) {
      setState(() => _pull = (_pull - n.overscroll).clamp(0.0, _maxPull));
    } else if (n is ScrollUpdateNotification && n.metrics.pixels < 0) {
      setState(() => _pull = (-n.metrics.pixels).clamp(0.0, _maxPull));
    } else if (n is ScrollEndNotification && _pull != 0) {
      setState(() => _pull = 0);
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    final refreshing = _status == RefreshIndicatorStatus.snap || _status == RefreshIndicatorStatus.refresh;
    final dragging = _status == RefreshIndicatorStatus.drag || _status == RefreshIndicatorStatus.armed;
    final dragProgress = _pull > 0
        ? (_pull / _threshold).clamp(0.0, 1.3)
        : (_status == RefreshIndicatorStatus.armed ? 1.0 : (dragging ? 0.45 : 0.0));
    final progress = refreshing ? 1.0 : dragProgress;
    final clamped = progress.clamp(0.0, 1.0);
    final targetY = refreshing
        ? 0.65
        : (dragging ? lerpDouble(-0.9, 0.65, clamped)! : -1.2);
    final targetScale = refreshing
        ? 1.0
        : (dragging ? lerpDouble(0.45, 1.0, clamped)! : 0.4);
    final targetOpacity = refreshing
        ? 1.0
        : (dragging ? (clamped * 1.4).clamp(0.0, 1.0) : 0.0);

    return Stack(
      children: [
        NotificationListener<ScrollNotification>(
          onNotification: _onScroll,
          child: RefreshIndicator.noSpinner(
            onRefresh: widget.onRefresh,
            onStatusChange: (s) {
              // far enough to let go: felt
              if (s == RefreshIndicatorStatus.armed) tick();
              setState(() {
                _status = s;
                if (s != RefreshIndicatorStatus.drag && s != RefreshIndicatorStatus.armed) _pull = 0;
              });
            },
            child: widget.child,
          ),
        ),
        Positioned(
          top: 0,
          left: 0,
          right: 0,
          child: IgnorePointer(
            child: SafeArea(
              child: Center(
                child: SpringValue(
                  target: targetY,
                  spring: Springs.expressiveDefaultSpatial,
                  builder: (context, y) => SpringValue(
                    target: targetScale,
                    spring: Springs.expressiveDefaultSpatial,
                    builder: (context, scale) => SpringValue(
                      target: targetOpacity,
                      spring: Springs.expressiveFastEffects,
                      builder: (context, opacity) {
                        final alpha = opacity.clamp(0.0, 1.0);
                        if (alpha <= 0.01 && !refreshing && !dragging) {
                          return const SizedBox.square(dimension: 48);
                        }
                        return FractionalTranslation(
                          translation: Offset(0, y),
                          child: Opacity(
                            opacity: alpha,
                            child: Transform.scale(
                              scale: scale.clamp(0.0, 1.5),
                              child: Material(
                                type: MaterialType.circle,
                                color: Colors.transparent,
                                elevation: 3,
                                child: LoadingIndicator(contained: true, progress: refreshing ? null : dragProgress),
                              ),
                            ),
                          ),
                        );
                      },
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ],
    );
  }
}

// ---- segmented list ------------------------------------------------------------

/// Expressive's segmented list: the rows of a group as separate containers
/// 2dp apart, the group's outer corners large (16dp) and the corners
/// between rows extra small (4dp), morphing to medium (12dp) on press or
/// selection on the fast spatial spring. Defaults to surfaceContainerLowest
/// in light mode and surfaceBright in dark mode so rows separate cleanly
/// from surfaceContainer pages, sheets, and dialogs; pass [color] when
/// sitting directly on surface.
class SegmentedList extends StatelessWidget {
  const SegmentedList({
    super.key,
    required this.children,
    this.padding = const EdgeInsets.symmetric(horizontal: 16),
    this.color,
    this.selected = const {},
  });
  final List<Widget> children;
  final EdgeInsetsGeometry padding;
  final Color? color;
  final Set<int> selected;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final tileColor =
        color ?? (theme.brightness == Brightness.light ? scheme.surfaceContainerLowest : scheme.surfaceBright);
    return Padding(
      padding: padding,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 2,
        children: [
          for (final (i, child) in children.indexed)
            _SegmentedRow(
              first: i == 0,
              last: i == children.length - 1,
              selected: selected.contains(i),
              color: tileColor,
              child: child,
            ),
        ],
      ),
    );
  }
}

class _SegmentedRow extends StatefulWidget {
  const _SegmentedRow({
    required this.first,
    required this.last,
    required this.selected,
    required this.color,
    required this.child,
  });
  final bool first;
  final bool last;
  final bool selected;
  final Color color;
  final Widget child;

  @override
  State<_SegmentedRow> createState() => _SegmentedRowState();
}

class _SegmentedRowState extends State<_SegmentedRow> {
  bool _pressed = false;

  void _setPressed(bool v) {
    if (v != _pressed) setState(() => _pressed = v);
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final morph = _pressed || widget.selected;
    final targetTop = morph ? 12.0 : (widget.first ? 16.0 : 4.0);
    final targetBottom = morph ? 12.0 : (widget.last ? 16.0 : 4.0);
    return Semantics(
      container: true,
      child: Listener(
        onPointerDown: (_) => _setPressed(true),
        onPointerUp: (_) => _setPressed(false),
        onPointerCancel: (_) => _setPressed(false),
        child: SpringValue(
          target: targetTop,
          spring: Springs.expressiveFastSpatial,
          builder: (context, top) => SpringValue(
            target: targetBottom,
            spring: Springs.expressiveFastSpatial,
            builder: (context, bottom) => SpringValue(
              target: widget.selected ? 1 : 0,
              spring: Springs.expressiveFastEffects,
              builder: (context, t) => Material(
                color: Color.lerp(widget.color, scheme.secondaryContainer, t.clamp(0.0, 1.0)),
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.vertical(
                    top: Radius.circular(top.clamp(0.0, 28.0)),
                    bottom: Radius.circular(bottom.clamp(0.0, 28.0)),
                  ),
                ),
                clipBehavior: Clip.antiAlias,
                child: widget.child,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

// ---- segmented menu ------------------------------------------------------------

/// The popup of a segmented menu: nothing of its own, since its groups are
/// the containers (SegmentedMenuTokens).
final segmentedMenuStyle = MenuStyle(
  backgroundColor: const WidgetStatePropertyAll(Colors.transparent),
  shadowColor: const WidgetStatePropertyAll(Colors.transparent),
  surfaceTintColor: const WidgetStatePropertyAll(Colors.transparent),
  elevation: const WidgetStatePropertyAll(0),
  padding: const WidgetStatePropertyAll(EdgeInsets.zero),
  shape: WidgetStatePropertyAll(RoundedRectangleBorder(borderRadius: BorderRadius.circular(16))),
);

/// Expressive's segmented menu: its [groups] as separate containers 2dp
/// apart, the menu's outer corners large (16dp) and the corners between
/// groups small (8dp), each group padded 4dp around its items. An item's
/// corners are extra small (4dp), but medium (12dp) where they meet their
/// group's rounder end.
class SegmentedMenu extends StatelessWidget {
  const SegmentedMenu({super.key, required this.groups});

  /// The groups, top to bottom; an empty one is left out.
  final List<List<Widget>> groups;

  List<List<Widget>> get _groups => [
    for (final g in groups)
      if (g.isNotEmpty) g,
  ];

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    const outer = Radius.circular(16), inner = Radius.circular(8);
    // an invisible 8dp at the end: a menu pushed against the window's edge
    // keeps that much air, as Material's menus do (the popup itself is
    // transparent, segmentedMenuStyle, so nothing shows there)
    return Padding(
      padding: const EdgeInsetsDirectional.only(end: 8, bottom: 8),
      child: ConstrainedBox(
        constraints: const BoxConstraints(minWidth: 200),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          spacing: 2,
          children: [
            for (final (g, items) in _groups.indexed)
              Material(
                color: scheme.surfaceContainer,
                elevation: 3,
                shadowColor: scheme.shadow,
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.vertical(
                    top: g == 0 ? outer : inner,
                    bottom: g == _groups.length - 1 ? outer : inner,
                  ),
                ),
                clipBehavior: Clip.antiAlias,
                child: Padding(
                  padding: const EdgeInsets.all(4),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    spacing: 2,
                    children: [
                      for (final (i, item) in items.indexed)
                        _SegmentedMenuPlace(first: i == 0, last: i == items.length - 1, child: item),
                    ],
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

/// Tells a [SegmentedMenuItem] where in its group it is.
class _SegmentedMenuPlace extends InheritedWidget {
  const _SegmentedMenuPlace({required this.first, required this.last, required super.child});
  final bool first;
  final bool last;

  @override
  bool updateShouldNotify(_SegmentedMenuPlace old) => old.first != first || old.last != last;
}

/// An item of a [SegmentedMenu]: 44dp tall, a 20dp icon 12dp from its
/// body-large label. [selected] (where it is the current place or choice)
/// puts it on tertiary container, its corners medium all round.
class SegmentedMenuItem extends StatelessWidget {
  const SegmentedMenuItem({
    super.key,
    required this.icon,
    required this.label,
    required this.onPressed,
    this.selected = false,
    this.trailing,
  });
  final IconData icon;
  final String label;
  final VoidCallback? onPressed;
  final bool selected;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final place = context.dependOnInheritedWidgetOfExactType<_SegmentedMenuPlace>();
    const snug = Radius.circular(4), round = Radius.circular(12);
    final ink = selected ? scheme.onTertiaryContainer : null;
    return MenuItemButton(
      style: MenuItemButton.styleFrom(
        backgroundColor: selected ? scheme.tertiaryContainer : null,
        foregroundColor: ink,
        disabledForegroundColor: ink,
        iconColor: ink,
        textStyle: selected ? theme.textTheme.bodyLargeEmphasized : null,
        shape: RoundedRectangleBorder(
          borderRadius: selected
              ? const BorderRadius.all(round)
              : BorderRadius.vertical(
                  top: (place?.first ?? true) ? round : snug,
                  bottom: (place?.last ?? true) ? round : snug,
                ),
        ),
      ),
      leadingIcon: Icon(icon),
      trailingIcon: trailing,
      onPressed: onPressed,
      child: Text(label),
    );
  }
}
