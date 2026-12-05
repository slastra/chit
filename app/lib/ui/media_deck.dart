/// The app's one media player, and what every player view shares: its
/// seek bar and time format.
library;

import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart' as mk;
import 'package:media_kit_video/media_kit_video.dart';

import '../core/protocol.dart';
import '../data/local_files.dart' as files;
import '../data/media.dart';
import '../state/providers.dart';
import 'expressive.dart';
import 'feedback.dart';

/// The app's one player, audio and video alike: starting one stops
/// whatever played before, and a video started on a card carries on full
/// screen.
final class MediaDeck {
  MediaDeck() : player = mk.Player() {
    // the first moment past the start: the picture is on screen
    _position = player.stream.position.listen((at) {
      if (at > Duration.zero && loading.value == null && current.value != null) framed.value = true;
    });
  }

  late final StreamSubscription<Duration> _position;

  /// media_kit's player. Its libmpv setup (no Lua scripts, stereo output)
  /// lives in the patched copy: third_party/media_kit/CHIT.md.
  final mk.Player player;
  final current = ValueNotifier<String?>(null);
  final loading = ValueNotifier<double?>(null);

  /// Whether the current video has shown a frame yet. Until then its views
  /// keep the poster up: the player is black (or still holds the last
  /// video's frame) between opening a file and drawing it.
  final framed = ValueNotifier(false);

  /// The picture, made the first time a video plays.
  VideoController get video => _video ??= VideoController(player);
  VideoController? _video;

  /// Where the picture shows: the place last asked to play it ("card",
  /// "note"), or "viewer" while the full-screen viewer is open (it puts
  /// back the place it covered when it closes). Other views of the playing
  /// video show its poster. On the web the picture is one <video> element,
  /// and a browser pauses a media element whenever it leaves the page, so
  /// two views drawing it at once would pull it back and forth. A place,
  /// not a widget: a card rebuilt under the viewer is still the card.
  final stage = ValueNotifier<String?>(null);

  void setStage(String? place) {
    if (stage.value == place) return;
    final playing = player.state.playing;
    stage.value = place;
    // a video with nowhere left to show it: paused, not heard unseen
    if (place == null) {
      if (playing && _kind == MediaKind.video) unawaited(player.pause());
      return;
    }
    // the move paused it on the web: carry on once it is in its new place
    if (kIsWeb && playing) {
      unawaited(Future<void>.delayed(const Duration(milliseconds: 150), player.play));
    }
  }

  /// How many views show each video per place ("card", "note", "viewer"), so
  /// closing the place where a video is actively staged (e.g. closing the
  /// desktop side pane while the card is still mounted) pauses it instead of
  /// leaving unstoppable audio playing unseen.
  final _views = <(String, String), int>{};

  void showing(String id, [String place = '']) {
    final key = (id, place);
    _views[key] = (_views[key] ?? 0) + 1;
  }

  void hidden(String id, [String place = '']) {
    final key = (id, place);
    final n = (_views[key] ?? 1) - 1;
    if (n > 0) {
      _views[key] = n;
      return;
    }
    _views.remove(key);
    if (current.value != id) return;
    if (place.isNotEmpty && stage.value == place) {
      setStage(null);
      return;
    }
    if (!_views.keys.any((k) => k.$1 == id)) unawaited(player.pause());
  }

  /// Counts the starts, so a slow one overtaken by another (or by [stop])
  /// leaves the newer one's state alone.
  int _turn = 0;

  /// What the player has on it: a video, or a sound.
  MediaKind? _kind;

  Future<void> toggle(Attachment a, Media media) async {
    if (current.value == a.id) {
      // nothing to pause while it is still being fetched: the player would
      // report playing with nothing loaded
      if (loading.value == null) await player.playOrPause();
      return;
    }
    final turn = ++_turn;
    _kind = a.kind;
    if (a.kind == MediaKind.video) video; // the picture needs its surface first
    // what played before stops now, not when the new one has arrived
    if (player.state.playing) unawaited(player.pause());
    current.value = a.id;
    framed.value = false;
    loading.value = 0;
    try {
      final String source;
      if (a.pending) {
        // its own copy; on the web an object URL for the kept Blob
        source = (await media.localUrl(a))!;
      } else if (files.hasFiles) {
        source = (await media.file(
          a,
          onProgress: (f) {
            if (turn == _turn) loading.value = f;
          },
        ))!;
      } else {
        source = (await media.url(a)).toString();
      }
      if (turn != _turn) return; // another started meanwhile
      await player.open(mk.Media(source));
      if (kIsWeb) {
        // the picture moving to the view that asked for it (this frame or
        // the next) pauses the element and cancels the start: start again
        await Future<void>.delayed(const Duration(milliseconds: 150));
        if (turn == _turn && !player.state.playing) await player.play();
      }
    } catch (_) {
      if (turn == _turn) {
        current.value = null;
        showMessage('Could not play ${a.name}');
      }
    } finally {
      if (turn == _turn) loading.value = null;
    }
  }

  /// Jumps [seconds] forward (or back), never past either end.
  Future<void> skip(int seconds) async {
    final to = player.state.position + Duration(seconds: seconds);
    final end = player.state.duration;
    await player.seek(to < Duration.zero ? Duration.zero : (to > end ? end : to));
  }

  /// Stops and unloads whatever is playing (the mini player's close).
  Future<void> stop() async {
    _turn++;
    current.value = null;
    loading.value = null;
    framed.value = false;
    await player.stop();
  }

  void dispose() {
    unawaited(_position.cancel());
    unawaited(player.dispose());
    current.dispose();
    loading.dispose();
    framed.dispose();
    stage.dispose();
  }
}

final mediaDeckProvider = Provider<MediaDeck>((ref) {
  final deck = MediaDeck();
  ref.onDispose(deck.dispose);
  return deck;
});

String formatDuration(Duration d) {
  final s = d.inSeconds;
  final h = s ~/ 3600;
  final m = (s % 3600) ~/ 60;
  final sec = (s % 60).toString().padLeft(2, '0');
  return h > 0 ? '$h:${m.toString().padLeft(2, '0')}:$sec' : '$m:$sec';
}

/// Position, a slider, and length, for any player. What has played is a
/// wavy line that travels while it plays, and settles flat when playback
/// pauses or the handle is dragged (expressive.dart's [WavyTrackShape]).
class SeekBar extends StatefulWidget {
  const SeekBar({super.key, required this.player, this.color});
  final mk.Player player;
  final Color? color;

  @override
  State<SeekBar> createState() => _SeekBarState();
}

class _SeekBarState extends State<SeekBar> with TickerProviderStateMixin {
  double? _dragging;
  bool _pointerDragging = false;

  // one wavelength a second; the amplitude comes and goes
  late final _wave = AnimationController(vsync: this, duration: const Duration(seconds: 1));
  late final _swell = AnimationController(vsync: this, duration: Durations.medium2);
  StreamSubscription<bool>? _playing;
  bool _still = false;

  @override
  void initState() {
    super.initState();
    _playing = widget.player.stream.playing.listen(_move);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _still = MediaQuery.disableAnimationsOf(context);
    _move(widget.player.state.playing);
  }

  void _move(bool playing) {
    if (!mounted) return;
    if (_still) {
      _wave.stop();
      _swell.value = 0;
      return;
    }
    if (playing && _dragging == null) {
      unawaited(_wave.repeat());
      unawaited(_swell.forward());
    } else {
      unawaited(
        _swell.reverse().whenComplete(() {
          if (mounted && _swell.isDismissed) _wave.stop();
        }),
      );
    }
  }

  @override
  void dispose() {
    unawaited(_playing?.cancel());
    _wave.dispose();
    _swell.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final p = widget.player;
    final style = Theme.of(
      context,
    ).textTheme.labelMedium?.copyWith(color: widget.color, fontFeatures: const [FontFeature.tabularFigures()]);
    return StreamBuilder(
      stream: p.stream.duration,
      initialData: p.state.duration,
      builder: (context, dur) => StreamBuilder(
        stream: p.stream.position,
        initialData: p.state.position,
        builder: (context, pos) {
          final total = dur.data ?? p.state.duration;
          final ms = total.inMilliseconds.toDouble();
          final at = _dragging ?? (ms == 0 ? 0.0 : (pos.data!.inMilliseconds / ms).clamp(0.0, 1.0));
          return Row(
            children: [
              Text(formatDuration(Duration(milliseconds: (at * ms).round())), style: style),
              Expanded(
                child: AnimatedBuilder(
                  animation: Listenable.merge([_wave, _swell]),
                  builder: (context, _) => SliderTheme(
                    data: SliderTheme.of(context).copyWith(
                      trackHeight: 4,
                      trackGap: 6,
                      thumbSize: const WidgetStatePropertyAll(Size(4, 28)),
                      trackShape: WavyTrackShape(phase: _wave.value, swell: Curves.easeInOut.transform(_swell.value)),
                    ),
                    child: Slider(
                      value: at,
                      onChangeStart: (_) {
                        _pointerDragging = true;
                        _dragging = at;
                        _move(false);
                      },
                      onChanged: ms == 0
                          ? null
                          : (v) {
                              if (_pointerDragging) {
                                setState(() => _dragging = v);
                              } else {
                                // Keyboard arrow adjustment: seek immediately without locking _dragging.
                                unawaited(p.seek(Duration(milliseconds: (v * ms).round())));
                              }
                            },
                      onChangeEnd: (v) async {
                        _pointerDragging = false;
                        await p.seek(Duration(milliseconds: (v * ms).round()));
                        if (!mounted) return;
                        setState(() => _dragging = null);
                        _move(p.state.playing);
                      },
                    ),
                  ),
                ),
              ),
              Text(formatDuration(total), style: style),
            ],
          );
        },
      ),
    );
  }
}

/// Plays or pauses [attachment] on the app's one player; it also starts it.
void togglePlayback(WidgetRef ref, Attachment attachment) {
  final media = ref.read(mediaProvider);
  if (media != null) unawaited(ref.read(mediaDeckProvider).toggle(attachment, media));
}

/// Builds with whether [attachment] is the one on the player, and playing.
class PlaybackBuilder extends ConsumerWidget {
  const PlaybackBuilder({super.key, required this.attachment, required this.builder});
  final Attachment attachment;
  final Widget Function(BuildContext context, MediaDeck deck, bool mine, bool playing) builder;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final deck = ref.watch(mediaDeckProvider);
    return ValueListenableBuilder(
      valueListenable: deck.current,
      builder: (context, current, _) => StreamBuilder(
        stream: deck.player.stream.playing,
        initialData: deck.player.state.playing,
        builder: (context, playing) {
          final mine = current == attachment.id;
          return builder(context, deck, mine, mine && (playing.data ?? false));
        },
      ),
    );
  }
}

/// A full player's seek bar, 48dp tall: the fetch's progress while the file
/// is on its way, then the seek bar; an empty space while another file is
/// on the player.
class DeckSeekBar extends StatelessWidget {
  const DeckSeekBar({super.key, required this.deck, required this.mine, this.color});
  final MediaDeck deck;
  final bool mine;
  final Color? color;

  @override
  Widget build(BuildContext context) => ValueListenableBuilder(
    valueListenable: deck.loading,
    builder: (context, loading, _) => !mine
        ? const SizedBox(height: 48)
        : loading != null
        ? SizedBox(
            height: 48,
            child: Center(child: WavyProgress(value: loading == 0 ? null : loading)),
          )
        : SeekBar(player: deck.player, color: color),
  );
}
