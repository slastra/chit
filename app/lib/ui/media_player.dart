import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart' as mk;
import 'package:media_kit_video/media_kit_video.dart';

import '../core/protocol.dart';
import '../state/providers.dart';
import 'attachments.dart';
import 'expressive.dart';

/// How far the player is through what it plays, 0 to 1, as it changes.
class _Progress extends StatelessWidget {
  const _Progress({super.key, required this.player, required this.builder});
  final mk.Player player;
  final Widget Function(BuildContext context, Duration at, Duration total) builder;

  @override
  Widget build(BuildContext context) => StreamBuilder(
    stream: player.stream.position,
    initialData: player.state.position,
    builder: (context, pos) => builder(context, pos.data ?? Duration.zero, player.state.duration),
  );
}

// ---- on a card ------------------------------------------------------------------

/// An audio file on a card: a play button, its name, and while it plays a
/// slim progress line and the time. The rest of the card still opens the
/// note.
class CardAudio extends ConsumerWidget {
  const CardAudio(this.attachment, {super.key, required this.ink});
  final Attachment attachment;
  final Color ink;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final a = attachment;
    return PlaybackBuilder(
      attachment: a,
      builder: (context, deck, mine, playing) => Row(
        children: [
          IconButton.filledTonal(
            tooltip: playing ? 'Pause' : 'Play ${a.name}',
            isSelected: playing,
            onPressed: () => togglePlayback(ref, a),
            icon: const Icon(Icons.play_arrow_rounded),
            selectedIcon: const Icon(Icons.pause_rounded),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  a.name,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: text.labelLarge?.copyWith(color: ink),
                ),
                const SizedBox(height: 6),
                if (!mine)
                  Text(kindLabel(a), style: text.labelSmall?.copyWith(color: ink.withValues(alpha: 0.7)))
                else
                  _Progress(
                    player: deck.player,
                    builder: (context, at, total) {
                      final ms = total.inMilliseconds;
                      return Row(
                        children: [
                          // the wave travels while it plays, and rests on pause
                          Expanded(
                            child: WavyProgress(
                              value: ms == 0 ? 0 : (at.inMilliseconds / ms).clamp(0.0, 1.0),
                              moving: playing,
                            ),
                          ),
                          const SizedBox(width: 8),
                          Text(
                            formatDuration(ms == 0 ? at : total - at),
                            style: text.labelSmall?.copyWith(color: ink.withValues(alpha: 0.7)),
                          ),
                        ],
                      );
                    },
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// A video on a card (or in a note), at its own shape: the server's size
/// for it, or the player's once it plays, else 16:9. No taller than
/// [maxHeight]: a taller one sits centered on black. Before it plays, its
/// poster frame (or a tonal tile) with a play button, its name and length;
/// playing, the picture, paused or played by a tap, with a slim progress
/// line and a button to open it full screen (where it keeps playing).
class InlineVideo extends ConsumerStatefulWidget {
  const InlineVideo(this.attachment, {super.key, required this.place, this.maxHeight = NoteImages.maxHeight});
  final Attachment attachment;

  /// Where it sits ("card", "note"): the picture shows in the place that
  /// last asked for it ([MediaDeck.stage]).
  final String place;
  final double maxHeight;

  /// The tile's shape: the video's own, kept between a tall phone video and
  /// a wide film so neither ends up a sliver.
  static double aspectOf(Attachment a, {int? playerWidth, int? playerHeight}) {
    final known =
        a.aspect ??
        (playerWidth != null && playerHeight != null && playerHeight > 0 ? playerWidth / playerHeight : null);
    return (known ?? 16 / 9).clamp(9 / 21, 21 / 9);
  }

  @override
  ConsumerState<InlineVideo> createState() => _InlineVideoState();
}

class _InlineVideoState extends ConsumerState<InlineVideo> {
  late final MediaDeck _deck = ref.read(mediaDeckProvider);

  @override
  void initState() {
    super.initState();
    _deck.showing(widget.attachment.id, widget.place);
  }

  @override
  void didUpdateWidget(InlineVideo old) {
    super.didUpdateWidget(old);
    if (old.attachment.id != widget.attachment.id || old.place != widget.place) {
      _deck.hidden(old.attachment.id, old.place);
      _deck.showing(widget.attachment.id, widget.place);
    }
  }

  @override
  void dispose() {
    _deck.hidden(widget.attachment.id, widget.place);
    super.dispose();
  }

  /// Plays it here: brought from another view if it is already on the
  /// player (and carried on), else started.
  void _start() {
    final a = widget.attachment;
    _deck.setStage(widget.place);
    if (_deck.current.value == a.id) {
      if (!_deck.player.state.playing && _deck.loading.value == null) unawaited(_deck.player.play());
    } else {
      togglePlayback(ref, a);
    }
  }

  @override
  Widget build(BuildContext context) {
    final a = widget.attachment;
    final poster = a.poster.isNotEmpty;
    final length = a.duration > 0 ? formatDuration(Duration(milliseconds: (a.duration * 1000).round())) : null;

    return PlaybackBuilder(
      attachment: a,
      builder: (context, deck, mine, playing) {
        Widget sized(int? pw, int? ph) {
          final aspect = InlineVideo.aspectOf(a, playerWidth: pw, playerHeight: ph);
          return LayoutBuilder(
            builder: (context, box) {
              final width = box.maxWidth.isFinite ? box.maxWidth : 360.0;
              final height = (width / aspect).clamp(0.0, widget.maxHeight);
              // the poster at the video's own shape, centered when the tile
              // is capped: the same place the picture will play in
              Widget posterImage() => Center(
                child: AspectRatio(
                  aspectRatio: aspect,
                  child: AttachmentImage(
                    a,
                    poster: true,
                    thumb: '1080x0',
                    width: double.infinity,
                    height: double.infinity,
                  ),
                ),
              );
              // the picture where it was last asked for; any other view of
              // it (the card under a detail pane) keeps its poster. The poster
              // is one layer throughout, kept (by its key) from the still tile
              // into playback, so starting never redraws it from nothing; it
              // fades off once the picture is on screen.
              return SizedBox(
                height: height,
                child: ValueListenableBuilder(
                  valueListenable: deck.stage,
                  builder: (context, stage, _) {
                    final here = mine && stage == widget.place;
                    return ColoredBox(
                      color: poster || here ? Colors.black : Theme.of(context).colorScheme.surfaceContainerHighest,
                      child: Stack(
                        fit: StackFit.expand,
                        children: [
                          if (here)
                            MouseRegion(
                              cursor: SystemMouseCursors.click,
                              child: GestureDetector(
                                key: const ValueKey('video'),
                                onTap: () => togglePlayback(ref, a),
                                child: Video(controller: deck.video, controls: NoVideoControls, fill: Colors.black),
                              ),
                            ),
                          if (poster)
                            ListenableBuilder(
                              key: const ValueKey('poster'),
                              listenable: Listenable.merge([deck.loading, deck.framed]),
                              builder: (context, child) => IgnorePointer(
                                child: AnimatedOpacity(
                                  opacity: !here || deck.loading.value != null || !deck.framed.value ? 1 : 0,
                                  duration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : Durations.short4,
                                  curve: Easing.standard,
                                  child: child,
                                ),
                              ),
                              child: posterImage(),
                            ),
                          here ? _playing(context, deck, playing) : _idle(context, poster, length, height),
                        ],
                      ),
                    );
                  },
                ),
              );
            },
          );
        }

        if (mine && a.aspect == null) {
          return StreamBuilder<int?>(
            stream: deck.player.stream.width,
            initialData: deck.player.state.width,
            builder: (_, w) => sized(w.data, deck.player.state.height),
          );
        }
        return sized(mine ? deck.player.state.width : null, mine ? deck.player.state.height : null);
      },
    );
  }

  /// Not started: the poster on black, or a tile in the card's highest
  /// surface tone when there is none (which reads as a tile on any
  /// background). The button in the room above the caption, never under
  /// it; on a tile too short for both at full size, the button steps down.
  Widget _idle(BuildContext context, bool poster, String? length, double height) {
    final a = widget.attachment;
    final scheme = Theme.of(context).colorScheme;
    final text = Theme.of(context).textTheme;
    // on a picture the caption is white on a scrim; on the tile, the tile's ink
    final ink = poster ? Colors.white : scheme.onSurfaceVariant;
    final caption = Padding(
      padding: const EdgeInsets.fromLTRB(12, 16, 8, 8),
      child: Row(
        children: [
          Icon(Icons.movie_outlined, size: 16, color: ink),
          const SizedBox(width: 6),
          Expanded(
            child: Text(
              a.name,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: text.labelMedium?.copyWith(color: ink),
            ),
          ),
          if (length != null) ...[
            const SizedBox(width: 8),
            Text(
              length,
              style: text.labelMedium?.copyWith(color: ink, fontFeatures: const [FontFeature.tabularFigures()]),
            ),
          ],
          if (a.pending) ...[const SizedBox(width: 8), UploadMark(a, size: 16, onImage: poster)],
        ],
      ),
    );
    return KeyedSubtree(
      key: const ValueKey('idle'),
      child: Column(
        children: [
          Expanded(
            child: Center(
              child: IconButton.filled(
                tooltip: 'Play ${a.name}',
                style: IconButton.styleFrom(
                  sizeVariant: height < 104 ? ButtonSizeVariant.small : ButtonSizeVariant.medium,
                ),
                onPressed: _start,
                icon: const Icon(Icons.play_arrow_rounded),
              ),
            ),
          ),
          if (poster)
            DecoratedBox(
              decoration: const BoxDecoration(
                gradient: LinearGradient(
                  begin: Alignment.topCenter,
                  end: Alignment.bottomCenter,
                  colors: [Color(0x00000000), Color(0x99000000)],
                ),
              ),
              child: caption,
            )
          else
            caption,
        ],
      ),
    );
  }

  /// On the player: what sits over the picture (and the poster, while
  /// the file is fetched): loading, the play button while paused, full
  /// screen, and the progress line.
  Widget _playing(BuildContext context, MediaDeck deck, bool playing) {
    final a = widget.attachment;
    return Stack(
      key: const ValueKey('playing'),
      fit: StackFit.expand,
      children: [
        // while it is fetched and until the picture is up, the loading
        // indicator where the play button was (a play button there reads
        // as a missed tap, and has nothing to play yet); it only shows
        // for a wait long enough to notice, and the two trade places
        ListenableBuilder(
          listenable: Listenable.merge([deck.loading, deck.framed]),
          builder: (context, _) {
            final busy = deck.loading.value != null || (playing && !deck.framed.value);
            return AnimatedSwitcher(
              duration: Durations.medium1,
              transitionBuilder: popIn,
              child: busy
                  ? const IgnorePointer(
                      key: ValueKey('busy'),
                      child: Center(child: SoonLoadingIndicator(contained: true)),
                    )
                  : playing
                  ? const SizedBox.shrink(key: ValueKey('playing'))
                  : Center(
                      key: const ValueKey('paused'),
                      child: IconButton.filled(
                        tooltip: 'Play',
                        style: IconButton.styleFrom(sizeVariant: ButtonSizeVariant.medium),
                        onPressed: () => togglePlayback(ref, a),
                        icon: const Icon(Icons.play_arrow_rounded),
                      ),
                    ),
            );
          },
        ),
        // bottom end, clear of the card's selection check, on a scrim
        // so it shows over any picture
        Positioned(
          right: 4,
          bottom: 8,
          child: IconButton(
            tooltip: 'Full screen',
            style: IconButton.styleFrom(backgroundColor: Colors.black54, foregroundColor: Colors.white),
            onPressed: () => openAttachment(context, a),
            icon: const Icon(Icons.fullscreen),
          ),
        ),
        // the foot: while the file comes down, how much of it has (a
        // softer white, and gliding rather than stepping between the
        // reports), then what has played. White on the picture: the
        // scheme's primary is black on the web's light theme, and would
        // vanish on a dark frame
        Positioned(
          left: 0,
          right: 0,
          bottom: 0,
          child: ValueListenableBuilder(
            valueListenable: deck.loading,
            builder: (context, loading, _) => AnimatedSwitcher(
              duration: Durations.medium1,
              child: loading != null
                  ? KeyedSubtree(
                      key: const ValueKey('fetching'),
                      child: loading == 0
                          ? const SizedBox(height: 4)
                          : TweenAnimationBuilder(
                              tween: Tween(begin: 0.0, end: loading),
                              duration: Durations.medium2,
                              curve: Easing.standard,
                              builder: (context, v, _) => LinearProgressIndicator(
                                value: v,
                                minHeight: 4,
                                color: Colors.white70,
                                backgroundColor: Colors.white24,
                              ),
                            ),
                    )
                  : _Progress(
                      key: const ValueKey('played'),
                      player: deck.player,
                      builder: (context, at, total) {
                        final ms = total.inMilliseconds;
                        return LinearProgressIndicator(
                          value: ms == 0 ? 0 : (at.inMilliseconds / ms).clamp(0.0, 1.0),
                          minHeight: 4,
                          color: Colors.white,
                          backgroundColor: Colors.white24,
                        );
                      },
                    ),
            ),
          ),
        ),
      ],
    );
  }
}

// ---- full screen -----------------------------------------------------------------

/// A video full screen, on the app's one player (so one started on a card
/// carries on here). The controls are Material's media pattern: a large
/// play button between back 10 and forward 10, a seek bar with the times
/// on a scrim; they fade while it plays, and come back on a tap or a move.
class VideoView extends ConsumerStatefulWidget {
  const VideoView(this.attachment, {super.key});
  final Attachment attachment;

  @override
  ConsumerState<VideoView> createState() => _VideoViewState();
}

class _VideoViewState extends ConsumerState<VideoView> {
  late final MediaDeck _deck = ref.read(mediaDeckProvider);

  /// The place the viewer took the picture from, given back on close.
  String? _covered;
  bool _shown = true;
  Timer? _hide;
  StreamSubscription<bool>? _playing;

  @override
  void initState() {
    super.initState();
    _deck.showing(widget.attachment.id, 'viewer');
    // after this build: the card's view of it rebuilds when the stage moves
    _covered = _deck.stage.value;
    scheduleMicrotask(() => _deck.setStage('viewer'));
    // start it, unless it is already the one playing (opened from a card)
    final media = ref.read(mediaProvider);
    if (_deck.current.value != widget.attachment.id && media != null) {
      unawaited(_deck.toggle(widget.attachment, media));
    }
    _playing = _deck.player.stream.playing.listen((p) => p ? _poke() : _show());
    _poke();
  }

  @override
  void dispose() {
    _hide?.cancel();
    unawaited(_playing?.cancel());
    final covered = _covered;
    scheduleMicrotask(() => _deck.setStage(covered));
    _deck.hidden(widget.attachment.id, 'viewer');
    super.dispose();
  }

  void _show() {
    _hide?.cancel();
    if (mounted) setState(() => _shown = true);
  }

  /// Shows the controls, and hides them again after a while if playing.
  void _poke() {
    _show();
    _hide = Timer(const Duration(seconds: 3), () {
      if (mounted && _deck.player.state.playing) setState(() => _shown = false);
    });
  }

  Future<void> _skip(int seconds) async {
    await _deck.skip(seconds);
    _poke();
  }

  @override
  Widget build(BuildContext context) {
    final a = widget.attachment;
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.space): () => togglePlayback(ref, a),
        const SingleActivator(LogicalKeyboardKey.arrowLeft): () => _skip(-10),
        const SingleActivator(LogicalKeyboardKey.arrowRight): () => _skip(10),
      },
      child: Focus(
        autofocus: true,
        child: MouseRegion(
          onHover: (_) => _poke(),
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: () => _shown && _deck.player.state.playing ? setState(() => _shown = false) : _poke(),
          child: PlaybackBuilder(
            attachment: a,
            builder: (context, deck, mine, playing) => Stack(
              fit: StackFit.expand,
              children: [
                if (mine) Video(controller: deck.video, controls: NoVideoControls, fill: Colors.black),
                // the poster until the picture is on screen, not black
                if (a.poster.isNotEmpty)
                  ListenableBuilder(
                    listenable: Listenable.merge([deck.loading, deck.framed]),
                    builder: (context, child) => IgnorePointer(
                      child: AnimatedOpacity(
                        opacity: !mine || deck.loading.value != null || !deck.framed.value ? 1 : 0,
                        duration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : Durations.short4,
                        curve: Easing.standard,
                        child: child,
                      ),
                    ),
                    child: AttachmentImage(a, poster: true, thumb: '1080x0', fit: BoxFit.contain),
                  ),
                IgnorePointer(
                  ignoring: !_shown,
                  child: AnimatedOpacity(
                    opacity: _shown ? 1 : 0,
                    duration: Durations.medium2,
                    curve: Easing.standard,
                    child: TickerMode(
                      // hidden, the seek bar's wave stops too
                      enabled: _shown,
                      child: Stack(
                        fit: StackFit.expand,
                        children: [
                          Center(
                            child: Row(
                              mainAxisSize: MainAxisSize.min,
                              spacing: 24,
                              children: [
                                IconButton(
                                  tooltip: 'Back 10 seconds',
                                  color: Colors.white,
                                  style: IconButton.styleFrom(sizeVariant: ButtonSizeVariant.medium),
                                  onPressed: mine ? () => _skip(-10) : null,
                                  icon: const Icon(Icons.replay_10_rounded),
                                ),
                                // while it is fetched, the loading indicator
                                // in the play button's place
                                ListenableBuilder(
                                  listenable: Listenable.merge([deck.loading, deck.framed]),
                                  builder: (context, _) => SizedBox.square(
                                    dimension: 96,
                                    child: AnimatedSwitcher(
                                      duration: Durations.medium1,
                                      transitionBuilder: popIn,
                                      child: mine && (deck.loading.value != null || (playing && !deck.framed.value))
                                          ? const SoonLoadingIndicator(key: ValueKey('busy'), size: 96, contained: true)
                                          : IconButton.filled(
                                              key: const ValueKey('button'),
                                              tooltip: playing ? 'Pause' : 'Play',
                                              style: IconButton.styleFrom(
                                                sizeVariant: ButtonSizeVariant.large,
                                                shapeVariant: playing
                                                    ? ButtonShapeVariant.square
                                                    : ButtonShapeVariant.round,
                                              ),
                                              onPressed: () => togglePlayback(ref, a),
                                              icon: Icon(playing ? Icons.pause_rounded : Icons.play_arrow_rounded),
                                            ),
                                    ),
                                  ),
                                ),
                                IconButton(
                                  tooltip: 'Forward 10 seconds',
                                  color: Colors.white,
                                  style: IconButton.styleFrom(sizeVariant: ButtonSizeVariant.medium),
                                  onPressed: mine ? () => _skip(10) : null,
                                  icon: const Icon(Icons.forward_10_rounded),
                                ),
                              ],
                            ),
                          ),
                          Positioned(
                            left: 0,
                            right: 0,
                            bottom: 0,
                            child: DecoratedBox(
                              decoration: const BoxDecoration(
                                gradient: LinearGradient(
                                  begin: Alignment.topCenter,
                                  end: Alignment.bottomCenter,
                                  colors: [Color(0x00000000), Color(0xB3000000)],
                                ),
                              ),
                              child: SafeArea(
                                top: false,
                                child: Padding(
                                  padding: const EdgeInsets.fromLTRB(16, 32, 16, 8),
                                  // how far the fetch is, where the seek bar
                                  // will be
                                  child: DeckSeekBar(deck: deck, mine: mine, color: Colors.white),
                                ),
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
        ),
      ),
    );
  }
}
