/// Notes pinned to Android's home screen: "Add to home screen" in a note's
/// menu, and keeping each pinned shortcut's name, color and mark in step
/// with its note (or turning it off when the note goes).
library;

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../data/replica.dart';
import '../state/providers.dart';
import 'note_colors.dart';

const _channel = MethodChannel('chit/shortcuts');

bool get _android => !kIsWeb && defaultTargetPlatform == TargetPlatform.android;

/// Whether this launcher can pin a note (Android 8 and up, and a launcher
/// that takes pins). Asked once.
final canPinNotesProvider = FutureProvider<bool>((ref) async {
  if (!_android) return false;
  try {
    return await _channel.invokeMethod<bool>('canPin') ?? false;
  } on Object {
    return false;
  }
});

/// What a pinned shortcut shows for [note]: its title (or first line), its
/// color, and a mark for a list, a drawing, or a note.
@visibleForTesting
Map<String, Object> shortcutOf(Library lib, Note note) {
  final items = lib.items[note.id] ?? const <Item>[];
  final drawing = (lib.attachments[note.id] ?? const <Attachment>[]).any((a) => a.isDrawing);
  final kind = note.isList ? 'list' : (drawing ? 'drawing' : 'note');
  String firstLine(String s) => s.split('\n').map((l) => l.trim()).firstWhere((l) => l.isNotEmpty, orElse: () => '');
  var title = note.title.trim();
  if (title.isEmpty) title = firstLine(note.body);
  if (title.isEmpty && items.isNotEmpty) title = firstLine(items.first.text);
  if (title.isEmpty) {
    title = switch (kind) {
      'list' => 'List',
      'drawing' => drawingName,
      _ => 'Note',
    };
  }
  final scheme = noteScheme(note.color, Brightness.light);
  return {
    'note': note.id,
    'title': title,
    'kind': kind,
    // the app icon's chocolate and caramel for a note with no color
    'background': (scheme?.primaryContainer ?? const Color(0xFF2A1710)).toARGB32(),
    'glyph': (scheme?.onPrimaryContainer ?? const Color(0xFFE8A874)).toARGB32(),
  };
}

/// Asks the launcher to pin [note]; it shows its own confirmation.
Future<bool> pinNote(Library lib, Note note) async {
  try {
    return await _channel.invokeMethod<bool>('pin', shortcutOf(lib, note)) ?? false;
  } on Object {
    return false;
  }
}

/// Keeps pinned notes current: after the notes change (and settle for a
/// moment), each pinned one is updated if its name, color or mark moved,
/// and turned off if its note is gone or in the trash.
final class PinnedNotes {
  PinnedNotes(this.ref);
  final WidgetRef ref;

  ProviderSubscription<AsyncValue<Library>>? _sub;
  Timer? _settle;
  final _sent = <String, String>{}; // what each shortcut was last told

  void start() {
    if (!_android) return;
    _sub = ref.listenManual<AsyncValue<Library>>(libraryProvider, (_, next) {
      if (next.value == null) return;
      _settle?.cancel();
      _settle = Timer(const Duration(seconds: 2), () => unawaited(_refresh()));
    }, fireImmediately: true);
  }

  void stop() {
    _settle?.cancel();
    _sub?.close();
  }

  Future<void> _refresh() async {
    final lib = ref.read(libraryProvider).value;
    if (lib == null) return;
    try {
      final pinned = await _channel.invokeListMethod<String>('pinned') ?? const [];
      final update = <Map<String, Object>>[];
      final gone = <String>[];
      for (final id in pinned) {
        final note = lib.note(id);
        final Object state;
        if (note == null || note.trashed.isNotEmpty) {
          state = 'gone';
        } else {
          state = shortcutOf(lib, note);
        }
        final key = jsonEncode(state);
        if (_sent[id] == key) continue;
        _sent[id] = key;
        if (state is Map<String, Object>) {
          update.add(state);
        } else {
          gone.add(id);
        }
      }
      if (update.isNotEmpty) await _channel.invokeMethod<void>('update', update);
      if (gone.isNotEmpty) await _channel.invokeMethod<void>('disable', gone);
    } on Object {
      // only decoration: the shortcut still opens the note
    }
  }
}
