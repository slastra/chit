import 'dart:async';
import 'dart:typed_data';

import 'package:http/http.dart' as http;

import '../core/protocol.dart';
import 'api.dart';
import 'local_files.dart' as files;
import 'replica.dart';

/// The largest file an attachment may hold (the server's
/// protocol.MaxAttachmentSize): 250 MB.
const maxAttachmentSize = 250 << 20;

/// A file picked, pasted, dropped or recorded, on its way to a note: a
/// [path] (on the web, an object URL), or its [bytes].
typedef NewFile = ({String name, int size, String? path, Uint8List? bytes});

/// Sizes the way people read them.
String formatSize(int bytes) {
  if (bytes < 1024) return '$bytes B';
  const units = ['KB', 'MB', 'GB'];
  var v = bytes / 1024;
  var i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return '${v.toStringAsFixed(v < 10 ? 1 : 0)} ${units[i]}';
}

/// Attachments for viewing: tokenized URLs, and on native platforms cached
/// downloads. A file still waiting to upload is read from its local copy.
final class Media {
  Media(this.api, this.replica);

  final ChitApi api;
  final Replica replica;

  // PocketBase's file tokens are short-lived; one serves many requests.
  String? _token;
  DateTime _tokenAt = DateTime(0);
  Future<String>? _tokenFetch;
  final _downloads = <String, Future<String>>{};

  Future<String> _fileToken() async {
    if (_token != null && DateTime.now().difference(_tokenAt) < const Duration(seconds: 90)) return _token!;
    return _tokenFetch ??= api
        .fileToken()
        .then((t) {
          _token = t;
          _tokenAt = DateTime.now();
          return t;
        })
        .whenComplete(() => _tokenFetch = null);
  }

  /// A URL for [a] (or an image thumbnail: "320x320", "1080x0"), or for a
  /// video's [poster] (thumbnails too).
  Future<Uri> url(Attachment a, {String? thumb, bool poster = false}) async =>
      api.fileUrl(a, await _fileToken(), thumb: a.isImage || poster ? thumb : null, poster: poster);

  /// A local file for [a]: its own copy while it waits to upload, else a
  /// cached download, or a video's [poster]. Null on the web, which has no
  /// files (use [url], or [localUrl] for a file not uploaded yet).
  Future<String?> file(
    Attachment a, {
    String? thumb,
    bool poster = false,
    void Function(double fraction)? onProgress,
  }) async {
    if (!files.hasFiles) return null;
    if (poster) {
      if (a.poster.isEmpty) return null;
      final path = await files.cachePath('poster-${thumb ?? 'file'}', a.id, a.poster);
      if (await files.cached(path) case final hit?) return hit;
      return _downloads[path] ??=
          (() async => files.saveDownload(path, await api.download(await url(a, thumb: thumb, poster: true))))()
              .whenComplete(() {
                _downloads.remove(path); // a block: see below
              });
    }
    if (a.pending) return a.local.isEmpty ? null : a.local;
    final variant = a.isImage && thumb != null ? thumb : 'file';
    final path = await files.cachePath(variant, a.id, a.name);
    if (await files.cached(path) case final hit?) return hit;
    try {
      return await (_downloads[path] ??= _download(a, thumb, variant, path, onProgress).whenComplete(() {
        // a block, not `=> _downloads.remove(path)`: that returns this very
        // future, and whenComplete would wait on it, forever
        _downloads.remove(path);
      }));
    } catch (_) {
      // offline, say: any copy of an image already here beats none
      if (a.isImage) {
        for (final other in const ['1080x0', 'file', '320x320']) {
          if (other == variant) continue;
          if (await files.cached(await files.cachePath(other, a.id, a.name)) case final hit?) return hit;
        }
      }
      rethrow;
    }
  }

  Future<String> _download(
    Attachment a,
    String? thumb,
    String variant,
    String path,
    void Function(double fraction)? onProgress,
  ) async {
    final body = await api.download(await url(a, thumb: thumb));
    var got = 0;
    final total = variant == 'file' ? a.size : 0;
    return files.saveDownload(
      path,
      body.map((chunk) {
        got += chunk.length;
        if (total > 0) onProgress?.call(got / total);
        return chunk;
      }),
    );
  }

  /// The attachment's original bytes across every platform and upload state
  /// (native local/cached file, web pending Blob/IndexedDB, or streamed download).
  /// Returns null only when a pending or native file is not available locally.
  Future<Uint8List?> readBytes(Attachment a) async {
    if (files.hasFiles) {
      final path = await file(a);
      return path == null ? null : files.readBytes(path);
    }
    if (a.pending) {
      final url = await localUrl(a);
      return url != null ? (await http.get(Uri.parse(url))).bodyBytes : pendingBytes(a);
    }
    final stream = await api.download(await url(a));
    final out = BytesBuilder(copy: false);
    await stream.forEach(out.add);
    return out.takeBytes();
  }

  /// Where a file still waiting to upload can be shown or played from: its
  /// own copy's path, or on the web an object URL for its kept Blob.
  Future<String?> localUrl(Attachment a) => files.localUrl(a.local);

  /// The bytes of a file the web build queued before files were kept as
  /// Blobs.
  Future<Uint8List?> pendingBytes(Attachment a) async => (await replica.upload(a.id))?.bytes;
}
