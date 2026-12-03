/// Link previews: what a linked page says it is (its picture, title and
/// site), on a note's card and in the note's list of links.
library;

import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/links.dart';
import '../core/protocol.dart';
import '../data/local_files.dart' as files;
import '../data/previews.dart';
import '../state/providers.dart';
import 'links_ui.dart';

/// A link's preview on a note's card: Material's media card, set into the
/// note on a tone of its ink so it reads on any note color. The page's
/// picture leads, then its site, title and description; a video's picture
/// carries a play mark. [compact] is a single row with a square picture,
/// for a note that already shows pictures of its own; a page whose picture
/// is about square, or which has none, gets the row too. The whole card
/// opens the link.
class LinkPreviewCard extends StatelessWidget {
  const LinkPreviewCard({
    super.key,
    required this.link,
    required this.preview,
    required this.ink,
    this.compact = false,
    this.radius = 12,
  });

  final Uri link;
  final LinkPreview preview;

  /// The note's text color, which the card's tone and text follow.
  final Color ink;
  final bool compact;
  final double radius;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final faint = ink.withValues(alpha: 0.72);
    final title = preview.title.isEmpty ? linkLabel(link) : preview.title;
    final site = preview.site.isEmpty ? link.host.replaceFirst(RegExp(r'^www\.'), '') : preview.site;
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      spacing: 2,
      children: [
        Text(
          site,
          style: text.labelMedium?.copyWith(color: faint),
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        ),
        Text(
          title,
          style: text.titleSmall?.copyWith(color: ink),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
        ),
        if (!compact && preview.description.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 2),
            child: Text(
              preview.description,
              style: text.bodySmall?.copyWith(color: faint),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ),
      ],
    );

    // a square-ish picture (a site's logo, often) would lose too much to a
    // wide crop: it sits beside the words instead
    final narrow = (preview.aspect ?? 2) < 1.3;
    final Widget content;
    if (compact || narrow || !preview.hasImage) {
      content = LayoutBuilder(
        builder: (context, box) {
          // a phone's two columns leave a card little room: a smaller
          // picture, and no tile at all for a page without one
          final tight = box.maxWidth < 240;
          final side = tight ? 56.0 : 72.0;
          final Widget? tile = preview.hasImage
              ? PreviewPicture(preview, thumb: '160x160', play: preview.isVideo ? 28 : 0)
              : tight
              ? null
              : ColoredBox(
                  color: ink.withValues(alpha: 0.06),
                  child: Icon(preview.isVideo ? Icons.play_circle_outline : Icons.link, color: faint),
                );
          // the picture runs the row's full height, at least square
          return IntrinsicHeight(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (tile != null)
                  SizedBox(
                    width: side,
                    child: ConstrainedBox(
                      constraints: BoxConstraints(minHeight: side),
                      child: tile,
                    ),
                  ),
                Expanded(
                  child: Padding(
                    padding: EdgeInsets.symmetric(horizontal: tight ? 10 : 12, vertical: 8),
                    child: Align(alignment: AlignmentDirectional.centerStart, child: words),
                  ),
                ),
              ],
            ),
          );
        },
      );
    } else {
      // a page's picture is drawn wide: Open Graph's 1.91:1, or a video's
      // 16:9, whatever shape it came in
      final aspect = (preview.aspect ?? 1.91).clamp(16 / 9, 1.91);
      content = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          AspectRatio(
            aspectRatio: aspect,
            child: PreviewPicture(preview, thumb: '640x0', play: preview.isVideo ? 56 : 0),
          ),
          Padding(padding: const EdgeInsets.fromLTRB(12, 10, 12, 12), child: words),
        ],
      );
    }

    return Semantics(
      link: true,
      label: '$title, $site',
      excludeSemantics: true,
      child: Tooltip(
        message: 'Open ${linkLabel(link)}',
        waitDuration: const Duration(milliseconds: 600),
        child: Material(
          color: ink.withValues(alpha: 0.07),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(radius)),
          clipBehavior: Clip.antiAlias,
          child: InkWell(onTap: () => unawaited(openLink(link)), child: content),
        ),
      ),
    );
  }
}

/// A preview's picture, filling its box, faded in once it has loaded,
/// with a play mark [play] dp across on a video's (0 for none). On native
/// builds it comes from a kept copy; on the web, from the server.
class PreviewPicture extends ConsumerStatefulWidget {
  const PreviewPicture(this.preview, {super.key, required this.thumb, this.play = 0});

  final LinkPreview preview;

  /// "160x160" (square) or "640x0" (its own shape).
  final String thumb;
  final double play;

  @override
  ConsumerState<PreviewPicture> createState() => _PreviewPictureState();
}

class _PreviewPictureState extends ConsumerState<PreviewPicture> {
  Future<ImageProvider?>? _image;
  String _key = '';

  Future<ImageProvider?> _resolve(Previews previews) async {
    if (files.hasFiles) {
      final p = await previews.imageFile(widget.preview, thumb: widget.thumb);
      return p == null ? null : files.fileImage(p);
    }
    return NetworkImage(previews.imageUrl(widget.preview, thumb: widget.thumb).toString());
  }

  @override
  Widget build(BuildContext context) {
    final previews = ref.watch(previewsProvider);
    final key = '${widget.preview.image}/${widget.thumb}';
    if (previews != null && key != _key) {
      _key = key;
      _image = _resolve(previews);
    }
    final scheme = Theme.of(context).colorScheme;
    final placeholder = ColoredBox(color: scheme.surfaceContainerHighest);
    final picture = FutureBuilder(
      future: _image,
      builder: (context, snap) {
        final image = snap.data;
        if (image == null) return placeholder;
        return Image(
          image: image,
          fit: BoxFit.cover,
          gaplessPlayback: true,
          excludeFromSemantics: true,
          errorBuilder: (_, _, _) => placeholder,
          frameBuilder: (context, child, frame, sync) => sync
              ? child
              : AnimatedOpacity(
                  opacity: frame == null ? 0 : 1,
                  duration: Durations.medium2,
                  curve: Easing.standardDecelerate,
                  child: child,
                ),
        );
      },
    );
    if (widget.play <= 0) return picture;
    return Stack(
      fit: StackFit.expand,
      children: [
        picture,
        // a light scrim, so the mark reads on a bright frame
        const ColoredBox(color: Color(0x1F000000)),
        Center(
          child: Container(
            width: widget.play,
            height: widget.play,
            decoration: BoxDecoration(
              color: scheme.primaryContainer,
              shape: BoxShape.circle,
              boxShadow: const [BoxShadow(color: Color(0x33000000), blurRadius: 6, offset: Offset(0, 2))],
            ),
            child: Icon(Icons.play_arrow_rounded, size: widget.play * 0.6, color: scheme.onPrimaryContainer),
          ),
        ),
      ],
    );
  }
}

/// [link]'s preview as it loads: null until it is known, and when the page
/// has none.
LinkPreview? watchPreview(WidgetRef ref, Uri? link) =>
    link == null ? null : ref.watch(linkPreviewProvider(Previews.keyOf(link))).value;
