/// Opening a note's pictures in the drawing editor: a drawing to carry on
/// with, or any other picture to mark up.
library;

import 'dart:typed_data';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:http/http.dart' as http;
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../core/roles.dart';
import '../data/local_files.dart' as files;
import '../data/media.dart';
import '../data/replica.dart';
import '../drawing/drawing_file.dart';
import '../drawing/editor.dart';
import '../state/providers.dart';
import 'app.dart' show themeSpecProvider;
import 'note_colors.dart';

/// Whether [me] may change [noteId]'s files: its owner or an editor, and
/// not while it is in the trash.
bool canEditFiles(Library lib, String noteId, String me) {
  final note = lib.note(noteId);
  if (note == null) return false;
  return canEdit(roleOf(note, lib.members[noteId] ?? const [], me)) && note.trashed.isEmpty;
}

/// Opens [a] in the editor and saves what comes back on its note. A
/// drawing's strokes come back to edit, and the new version replaces it;
/// any other picture is drawn over, and the result is added beside it.
Future<void> editDrawing(BuildContext context, Attachment a) async {
  final c = ProviderScope.containerOf(context);
  final media = c.read(mediaProvider);
  if (media == null) return;
  final rootTheme = Theme.of(Navigator.of(context, rootNavigator: true).context);
  final noteColor = c.read(libraryProvider).value?.note(a.note)?.color ?? '';
  final editorTheme = noteTheme(noteColor, rootTheme.brightness, c.read(themeSpecProvider).value);
  final saved = await openDrawing(context, source: () => _original(media, a), theme: editorTheme);
  // the page that asked may be gone by now (a viewer whose drawing this
  // replaces): what follows needs only the container
  if (saved == null) return;
  final replica = c.read(replicaProvider);
  String? replaces;
  if (a.isDrawing) {
    replaces = a.id;
    if (a.pending) {
      // never sent: the new version takes its place in the queue, and
      // replaces whatever it was going to
      replaces = a.replaces.isEmpty ? null : a.replaces;
      await replica.dropUpload(a.id);
    }
  }
  await attachFiles(replica, c.read(engineProvider), a.note, [saved], replaces: replaces);
}

/// [a]'s own bytes, never a thumbnail: a drawing's strokes are only in the
/// original.
Future<Uint8List> _original(Media media, Attachment a) async {
  Uint8List bytes;
  if (files.hasFiles) {
    final path = await media.file(a);
    if (path == null) throw const DrawingLoadError("That picture isn't on this device yet.");
    bytes = await files.readBytes(path);
  } else if (a.pending) {
    final url = await media.localUrl(a);
    final kept = url == null ? await media.pendingBytes(a) : (await http.get(Uri.parse(url))).bodyBytes;
    if (kept == null) throw const DrawingLoadError("That picture isn't on this device yet.");
    bytes = kept;
  } else {
    final body = await media.api.download(await media.url(a));
    final all = BytesBuilder(copy: false);
    await body.forEach(all.add);
    bytes = all.takeBytes();
  }
  // offline, the media cache may hand back a thumbnail, which has lost the
  // strokes: better to say so than to open a flat copy
  if (a.isDrawing && unpackDrawing(bytes).drawing == null) {
    throw const DrawingLoadError("That drawing hasn't downloaded yet. Try again when you're online.");
  }
  return bytes;
}
