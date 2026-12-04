/// A saved drawing: an ordinary PNG, so everything that shows pictures
/// shows it, carrying its strokes in a private chunk (`chDw`, zlib'd JSON)
/// and, for a marked-up photo, the photo itself (`chBg`), so it opens again
/// as strokes over the untouched photo.
///
/// Both chunk types are ancillary, private and safe to copy (PNG 1.2,
/// section 3.3): a reader that doesn't know them skips them. Thumbnails
/// re-encode the picture and drop them, which is why the editor always
/// opens the original.
library;

import 'dart:convert';
import 'dart:typed_data';

import 'package:archive/archive.dart';

import 'model.dart';

const strokesChunk = 'chDw';
const photoChunk = 'chBg';

const _signature = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A];

bool isPng(Uint8List bytes) {
  if (bytes.length < 8) return false;
  for (var i = 0; i < 8; i++) {
    if (bytes[i] != _signature[i]) return false;
  }
  return true;
}

/// The chunks of [png] whose type is in [types], by type (the first of
/// each). Empty for anything that isn't a well-formed PNG.
Map<String, Uint8List> readChunks(Uint8List png, Set<String> types) {
  final found = <String, Uint8List>{};
  if (!isPng(png)) return found;
  final data = ByteData.sublistView(png);
  var at = 8;
  while (at + 12 <= png.length) {
    final length = data.getUint32(at);
    final type = String.fromCharCodes(png, at + 4, at + 8);
    final end = at + 12 + length;
    if (end > png.length) break;
    if (types.contains(type) && !found.containsKey(type)) {
      found[type] = Uint8List.sublistView(png, at + 8, at + 8 + length);
    }
    if (type == 'IEND') break;
    at = end;
  }
  return found;
}

/// [png] with [chunks] added just before its end, replacing any of the
/// same types already there, and without any of the types in [drop].
Uint8List writeChunks(Uint8List png, Map<String, Uint8List> chunks, {Set<String> drop = const {}}) {
  if (!isPng(png)) throw const FormatException('not a PNG');
  final out = BytesBuilder(copy: false)..add(png.sublist(0, 8));
  final data = ByteData.sublistView(png);
  var at = 8;
  Uint8List? end;
  while (at + 12 <= png.length) {
    final length = data.getUint32(at);
    final type = String.fromCharCodes(png, at + 4, at + 8);
    final next = at + 12 + length;
    if (next > png.length) throw const FormatException('a PNG cut short');
    final whole = Uint8List.sublistView(png, at, next);
    if (type == 'IEND') {
      end = whole;
      break;
    }
    if (!chunks.containsKey(type) && !drop.contains(type)) out.add(whole);
    at = next;
  }
  if (end == null) throw const FormatException('a PNG with no end');
  for (final MapEntry(key: type, value: body) in chunks.entries) {
    out.add(_chunk(type, body));
  }
  out.add(end);
  return out.takeBytes();
}

Uint8List _chunk(String type, Uint8List body) {
  final typeBytes = ascii.encode(type);
  assert(typeBytes.length == 4);
  final out = Uint8List(12 + body.length);
  final data = ByteData.sublistView(out)..setUint32(0, body.length);
  out
    ..setRange(4, 8, typeBytes)
    ..setRange(8, 8 + body.length, body);
  // the CRC covers the type and the data, not the length
  data.setUint32(8 + body.length, getCrc32(Uint8List.sublistView(out, 4, 8 + body.length)));
  return out;
}

/// A picture with its drawing put inside: [png] as rendered, [d]'s
/// strokes, and the [photo] it was drawn over, if any.
Uint8List packDrawing(Uint8List png, Drawing d, {Uint8List? photo}) => writeChunks(
  png,
  {strokesChunk: ZLibEncoder().encodeBytes(utf8.encode(jsonEncode(d.toJson()))), photoChunk: ?photo},
  drop: const {strokesChunk, photoChunk},
);

/// What a file opened for drawing holds: the strokes when it is a drawing
/// saved here, and the picture to draw over (a marked-up drawing's photo,
/// or the file itself when it is any other picture).
({Drawing? drawing, Uint8List? photo}) unpackDrawing(Uint8List bytes) {
  final chunks = readChunks(bytes, const {strokesChunk, photoChunk});
  final packed = chunks[strokesChunk];
  if (packed == null) return (drawing: null, photo: bytes);
  try {
    final json = jsonDecode(utf8.decode(ZLibDecoder().decodeBytes(packed))) as Map<String, Object?>;
    return (drawing: Drawing.fromJson(json), photo: chunks[photoChunk]);
  } catch (_) {
    // unreadable strokes: the picture is all there is
    return (drawing: null, photo: bytes);
  }
}
