/// Link previews for showing: asked of the server once per link, kept in
/// memory, and on native builds kept on disk too (the page's picture
/// included), so a board shows them offline.
library;

import 'dart:async';
import 'dart:convert';

import '../core/protocol.dart';
import 'api.dart';
import 'local_files.dart' as files;

final class Previews {
  Previews(this.api, {DateTime Function()? now}) : _now = now ?? DateTime.now;

  final ChitApi api;
  final DateTime Function() _now;

  /// How long a kept preview is shown before it is asked for again (the
  /// server reads the page again after a week too).
  static const keep = Duration(days: 7);

  /// How long to wait before asking again after the server couldn't be
  /// reached.
  static const retry = Duration(minutes: 1);

  final _known = <String, LinkPreview?>{}; // null: the page has none
  final _asking = <String, Future<LinkPreview?>>{};
  final _failedAt = <String, DateTime>{};
  final _images = <String, Future<String?>>{};

  /// The form a link is asked and kept under: no fragment, as the server
  /// keys it.
  static String keyOf(Uri link) => link.removeFragment().toString();

  /// What is already known about [link] without asking: a preview, or
  /// null for none or not yet. [known] tells the two apart.
  LinkPreview? peek(Uri link) => _known[keyOf(link)];
  bool known(Uri link) => _known.containsKey(keyOf(link));

  /// [link]'s preview, or null when its page has none or the server can't
  /// be reached (asked again a minute later).
  Future<LinkPreview?> get(Uri link) async {
    final key = keyOf(link);
    if (_known.containsKey(key)) return _known[key];
    if (_failedAt[key] case final at? when _now().difference(at) < retry) return null;
    return _asking[key] ??= _ask(key).whenComplete(() {
      _asking.remove(key); // a block: whenComplete would wait on its own future
    });
  }

  Future<LinkPreview?> _ask(String key) async {
    final kept = await _readKept(key);
    if (kept != null && _now().difference(kept.at) < keep) return _known[key] = kept.preview;
    try {
      final p = await api.preview(Uri.parse(key));
      _failedAt.remove(key);
      _known[key] = p;
      await _keep(key, p);
      return p;
    } catch (_) {
      // offline, say: an old preview beats none
      if (kept != null) return _known[key] = kept.preview;
      _failedAt[key] = _now();
      return null;
    }
  }

  /// A local copy of [p]'s picture (native builds only; null on the web,
  /// which uses [imageUrl] and the browser's cache).
  Future<String?> imageFile(LinkPreview p, {required String thumb}) {
    if (!files.hasFiles || !p.hasImage) return Future.value();
    final id = _hash(p.image);
    return _images['$id/$thumb'] ??= () async {
      try {
        final path = await files.cachePath('preview-$thumb', id, 'image');
        if (await files.cached(path) case final hit?) return hit;
        return await files.saveDownload(path, await api.download(imageUrl(p, thumb: thumb)));
      } catch (_) {
        _images.remove('$id/$thumb'); // offline, say: try again next time
        return null;
      }
    }();
  }

  Uri imageUrl(LinkPreview p, {required String thumb}) => api.previewImageUrl(p, thumb: thumb);

  Future<({LinkPreview? preview, DateTime at})?> _readKept(String key) async {
    if (!files.hasFiles) return null;
    try {
      final path = await files.cachePath('preview', _hash(key), 'preview.json');
      if (await files.cached(path) == null) return null;
      final j = jsonDecode(utf8.decode(await files.readBytes(path))) as Map<String, Object?>;
      final p = j['preview'];
      return (
        preview: p is Map ? LinkPreview(p.cast()) : null,
        at: DateTime.fromMillisecondsSinceEpoch((j['at'] as num?)?.toInt() ?? 0),
      );
    } catch (_) {
      return null; // unreadable: ask again
    }
  }

  Future<void> _keep(String key, LinkPreview? p) async {
    if (!files.hasFiles) return;
    try {
      final path = await files.cachePath('preview', _hash(key), 'preview.json');
      final body = jsonEncode({'at': _now().millisecondsSinceEpoch, 'preview': p?.json});
      await files.saveDownload(path, Stream.value(utf8.encode(body)));
    } catch (_) {
      // only a cache
    }
  }
}

/// A short file-safe name for [s]: two 32-bit FNV-1a hashes (64-bit
/// integers don't survive the web build).
String _hash(String s) {
  var a = 0x811c9dc5, b = 0x050c5d1f;
  for (final c in utf8.encode(s)) {
    a = ((a ^ c) * 0x01000193) & 0xffffffff;
    b = ((b ^ c) * 0x01000193) & 0xffffffff;
  }
  return a.toRadixString(16).padLeft(8, '0') + b.toRadixString(16).padLeft(8, '0');
}
