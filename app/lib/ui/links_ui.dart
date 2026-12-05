/// Links in notes, opened: the editor's list of them and the card's mark.
library;

import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../core/links.dart';
import 'link_preview.dart';
import 'expressive.dart';
import 'feedback.dart';

/// Opens [uri] in the browser (or the app that handles it).
Future<void> openLink(Uri uri) async {
  try {
    if (await launchUrl(uri, mode: LaunchMode.externalApplication)) return;
  } catch (_) {
    // reported below
  }
  showMessage("Couldn't open ${linkLabel(uri)}");
}

/// The links in a note, under its text: a row each, opened with a tap, as
/// a segmented list. A link whose page has a preview shows its picture and
/// title, with the link itself below.
class NoteLinks extends ConsumerWidget {
  const NoteLinks({super.key, required this.links});
  final List<Uri> links;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    // On a full-page uncolored light note (surface == surfaceBright), a
    // surfaceContainerLowest tile barely clears the page; surfaceContainer does.
    final tileColor = theme.brightness == Brightness.light && scheme.surface == scheme.surfaceBright
        ? scheme.surfaceContainer
        : null;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: SegmentedList(
        padding: EdgeInsets.zero,
        color: tileColor,
        children: [
          for (final uri in links)
            if (watchPreview(ref, uri) case final p?)
              ListTile(
                leading: p.hasImage
                    ? ClipRRect(
                        borderRadius: BorderRadius.circular(12),
                        child: SizedBox.square(
                          dimension: 56,
                          child: PreviewPicture(p, thumb: '160x160', play: p.isVideo ? 24 : 0),
                        ),
                      )
                    : Icon(p.isVideo ? Icons.play_circle_outline : Icons.link, color: scheme.onSurfaceVariant),
                title: Text(
                  p.title.isEmpty ? uri.host.replaceFirst(RegExp(r'^www\.'), '') : p.title,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
                subtitle: Text(
                  p.site.isEmpty ? linkLabel(uri) : '${p.site} · ${linkLabel(uri)}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
                trailing: const Icon(Icons.open_in_new, size: 20),
                onTap: () => unawaited(openLink(uri)),
              )
            else
              ListTile(
                leading: Icon(Icons.link, color: scheme.onSurfaceVariant),
                title: Text(uri.host.replaceFirst(RegExp(r'^www\.'), ''), maxLines: 1, overflow: TextOverflow.ellipsis),
                subtitle: Text(linkLabel(uri), maxLines: 1, overflow: TextOverflow.ellipsis),
                trailing: const Icon(Icons.open_in_new, size: 20),
                onTap: () => unawaited(openLink(uri)),
              ),
        ],
      ),
    );
  }
}
