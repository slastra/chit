/// chit's wire types, mirroring internal/protocol in the chit repo. The
/// server speaks these over REST and SSE; docs/design.md is the contract.
library;

import 'dart:convert';

/// Collections that clients write through ops.
abstract final class Collections {
  static const notes = 'notes';
  static const items = 'items';
  static const labels = 'labels';
  static const noteState = 'note_state';
  static const members = 'note_members';
  static const attachments = 'attachments';
}

typedef Clocks = Map<String, String>;
typedef Json = Map<String, Object?>;

Clocks _clocks(Object? v) => {for (final MapEntry(:key, :value) in ((v as Map?) ?? const {}).entries) '$key': '$value'};

/// One field of one record. For note_state, [id] is the note's id.
final class Op {
  const Op({
    required this.collection,
    required this.id,
    required this.field,
    required this.value,
    required this.hlc,
    this.base = '',
  });

  final String collection;
  final String id;
  final String field;
  final Object? value;
  final String hlc;

  /// For free text (a title, a body, an item's text): the clock of the
  /// value this edit started from. If someone else wrote the field since,
  /// the server merges the two edits rather than keeping the later.
  final String base;

  Json toJson() => {
    'collection': collection,
    'id': id,
    'field': field,
    'value': value,
    'hlc': hlc,
    if (base.isNotEmpty) 'base': base,
  };

  factory Op.fromJson(Json j) => Op(
    collection: j['collection']! as String,
    id: j['id']! as String,
    field: j['field']! as String,
    value: j['value'],
    hlc: j['hlc']! as String,
    base: j['base'] as String? ?? '',
  );
}

/// The server's verdict on one op. [stale]: a newer write holds the field.
typedef OpResult = ({bool applied, bool stale, String? error});

OpResult opResultFromJson(Json j) =>
    (applied: j['applied'] == true, stale: j['stale'] == true, error: j['error'] as String?);

/// Change kinds in the feed.
enum ChangeKind {
  set,
  record,
  remove,
  revoke;

  static ChangeKind parse(String s) => values.firstWhere((k) => k.name == s, orElse: () => set);
}

final class Change {
  const Change({
    required this.seq,
    required this.kind,
    required this.collection,
    required this.record,
    this.field = '',
    this.value,
    this.hlc = '',
    this.by = '',
  });

  final int seq;
  final ChangeKind kind;
  final String collection;
  final String record;
  final String field;
  final Object? value;
  final String hlc;
  final String by;

  factory Change.fromJson(Json j) => Change(
    seq: (j['seq'] as num?)?.toInt() ?? 0,
    kind: ChangeKind.parse(j['kind'] as String? ?? 'set'),
    collection: j['collection'] as String? ?? '',
    record: j['record'] as String? ?? '',
    field: j['field'] as String? ?? '',
    value: j['value'],
    hlc: j['hlc'] as String? ?? '',
    by: j['by'] as String? ?? '',
  );
}

final class Person {
  const Person({required this.id, required this.name, required this.email});
  final String id;
  final String name;
  final String email;

  String get display => name.isNotEmpty ? name : email;

  factory Person.fromJson(Json j) =>
      Person(id: j['id'] as String? ?? '', name: j['name'] as String? ?? '', email: j['email'] as String? ?? '');
  Json toJson() => {'id': id, 'name': name, 'email': email};
}

/// Sensitive lock values on [Note.sensitive]. Any active lock keeps the note
/// and its attachments off external AI models, embeddings, link fetches and
/// MCP while leaving the note's own words searchable locally.
abstract final class SensitiveState {
  static const none = '';
  static const user = 'user';
  static const auto = 'auto';
  static const ai = 'ai';
  static const off = 'off';

  static bool isLocked(String v) => v == user || v == auto || v == ai;
  static bool isAutomatic(String v) => v == auto || v == ai;
}

/// Records as the replica keeps them: their wire JSON. These typed views
/// read that JSON; the replica merges the maps field by field. A view is
/// made fresh from a stored row and never changed, so what is costly to
/// read (parsed, split, copied) is worked out once.
final class Note {
  Note(this.json);
  final Json json;

  String get id => json['id'] as String? ?? '';
  String get owner => json['owner'] as String? ?? '';
  String get kind => json['kind'] as String? ?? 'text';
  bool get isList => kind == 'list';
  String get title => json['title'] as String? ?? '';
  String get body => json['body'] as String? ?? '';
  String get color => json['color'] as String? ?? '';
  String get sensitive => json['sensitive'] as String? ?? '';
  bool get isSensitive => SensitiveState.isLocked(sensitive);
  bool get isAutoSensitive => SensitiveState.isAutomatic(sensitive);
  String get trashed => json['trashed'] as String? ?? '';
  bool get deleted => json['deleted'] == true;
  String get created => json['created'] as String? ?? '';
  String get updated => json['updated'] as String? ?? '';
  Clocks get clocks => _clocks(json['clocks']);

  /// What to show: the title, else the start of the body.
  late final String label = () {
    if (title.isNotEmpty) return title;
    final line = body.trim().split('\n').first;
    return line.isEmpty ? '' : (line.length > 60 ? '${line.substring(0, 60)}…' : line);
  }();
}

final class Item {
  Item(this.json);
  final Json json;

  String get id => json['id'] as String? ?? '';
  String get note => json['note'] as String? ?? '';
  String get text => json['text'] as String? ?? '';
  bool get checked => json['checked'] == true;
  String get order => json['order'] as String? ?? '';
  int get indent => (json['indent'] as num?)?.toInt() ?? 0;
  bool get deleted => json['deleted'] == true;
  Clocks get clocks => _clocks(json['clocks']);
}

final class Member {
  Member(this.json);
  final Json json;

  String get id => json['id'] as String? ?? '';
  String get note => json['note'] as String? ?? '';
  String get user => json['user'] as String? ?? '';
  String get role => json['role'] as String? ?? 'editor';
}

/// One of the reader's labels (each person has their own).
final class Label {
  Label(this.json);
  final Json json;

  String get id => json['id'] as String? ?? '';
  String get name => json['name'] as String? ?? '';
  bool get deleted => json['deleted'] == true;
  Clocks get clocks => _clocks(json['clocks']);
}

/// The reader's own view of a note: what stays private to each person on a
/// shared note (pinned, archived, labels, reminder, place on the board).
final class NoteState {
  NoteState(this.json);
  final Json json;

  String get note => json['note'] as String? ?? '';
  bool get pinned => json['pinned'] == true;
  bool get archived => json['archived'] == true;
  late final List<String> labels = List.unmodifiable(((json['labels'] as List?) ?? const []).cast<String>());
  String get reminder => json['reminder'] as String? ?? '';
  bool get reminderDone => json['reminder_done'] == true;

  /// Where this person put the note on their board ("" until moved).
  String get order => json['order'] as String? ?? '';
  Clocks get clocks => _clocks(json['clocks']);
}

final class Attachment {
  Attachment(this.json);
  final Json json;

  String get id => json['id'] as String? ?? '';
  String get note => json['note'] as String? ?? '';
  String get file => json['file'] as String? ?? '';
  String get name => json['name'] as String? ?? '';
  int get size => (json['size'] as num?)?.toInt() ?? 0;
  String get type => json['type'] as String? ?? '';
  bool get deleted => json['deleted'] == true;
  String get created => json['created'] as String? ?? '';

  /// A video's poster frame (a JPEG with picture thumbnails), its
  /// picture's size as it plays, and its length in seconds: what the
  /// server read from it. Empty and zero when it couldn't.
  String get poster => json['poster'] as String? ?? '';
  int get width => (json['width'] as num?)?.toInt() ?? 0;
  int get height => (json['height'] as num?)?.toInt() ?? 0;
  double get duration => (json['duration'] as num?)?.toDouble() ?? 0;

  /// Width over height, when the server read it.
  double? get aspect => width > 0 && height > 0 ? width / height : null;

  /// What the app does with it: show, play, page through, or offer.
  late final MediaKind kind = MediaKind.of(type, name);
  bool get isImage => kind == MediaKind.image;

  /// A drawing made here: it opens in the editor rather than the viewer.
  bool get isDrawing => name.startsWith('$drawingName, ') && name.toLowerCase().endsWith('.png') && isImage;

  /// On a file waiting to upload: the attachment it replaces once it
  /// lands (an edited drawing), hidden meanwhile.
  String get replaces => json['replaces'] as String? ?? '';

  /// A file on its way, in words: waiting, or how far it has got.
  static String uploadStatus(double? progress) =>
      progress == null ? 'Waiting to upload' : 'Uploading ${(progress * 100).round()}%';

  /// Set only on this device, for a file still waiting to upload.
  bool get pending => json['pending'] == true;
  String get local => json['local'] as String? ?? '';

  String get path => '/api/files/${Collections.attachments}/$id/$file';
  String get posterPath => '/api/files/${Collections.attachments}/$id/$poster';
}

/// What the server read from a linked page: its title, description, site
/// and picture. [image] is a public path on the server (no file token);
/// add ?thumb=160x160 or ?thumb=640x0.
final class LinkPreview {
  LinkPreview(this.json);
  final Json json;

  String get url => json['url'] as String? ?? '';
  String get title => json['title'] as String? ?? '';
  String get description => json['description'] as String? ?? '';
  String get site => json['site'] as String? ?? '';
  String get image => json['image'] as String? ?? '';
  int get imageWidth => (json['imageWidth'] as num?)?.toInt() ?? 0;
  int get imageHeight => (json['imageHeight'] as num?)?.toInt() ?? 0;

  /// A video page (YouTube's, say): shown with a play mark.
  bool get isVideo => json['kind'] == 'video';
  bool get hasImage => image.isNotEmpty;

  /// The picture's width over height, when known.
  double? get aspect => imageWidth > 0 && imageHeight > 0 ? imageWidth / imageHeight : null;
}

/// What a recorded voice memo's name starts with; a file named so gets the
/// microphone mark rather than a note's.
const voiceMemoName = 'Voice memo';

/// What a drawing's name starts with: a PNG named so opens in the drawing
/// editor, its strokes inside it (see drawing/drawing_file.dart).
const drawingName = 'Drawing';

/// How a file is shown. By MIME type, falling back to the name's extension
/// (the server sniffs types, and a sniff can come back as octet-stream).
enum MediaKind {
  image,
  video,
  audio,
  pdf,
  other;

  static MediaKind of(String type, String name) {
    final t = type.toLowerCase();
    final ext = name.contains('.') ? name.split('.').last.toLowerCase() : '';
    if (t.startsWith('image/') && t != 'image/svg+xml') return image;
    // a voice memo is AAC in an MP4 container, which sniffs as video: the
    // name says it is the sound-only use of a container video shares
    if ((t == 'video/mp4' || t == 'video/webm' || t == 'application/ogg') &&
        const {'m4a', 'weba', 'oga', 'opus'}.contains(ext)) {
      return audio;
    }
    if (t.startsWith('video/')) return video;
    if (t.startsWith('audio/')) return audio;
    if (t == 'application/pdf') return pdf;
    // no type worth reading (octet-stream, say): the name's
    final guessed = guessType(name);
    return guessed == 'application/octet-stream' ? other : of(guessed, name);
  }
}

/// Everything the caller can see, as of [seq].
final class Snapshot {
  const Snapshot({required this.seq, required this.records});
  final int seq;

  /// collection -> records, as wire JSON.
  final Map<String, List<Json>> records;

  factory Snapshot.fromJson(Json j) {
    List<Json> list(String key) => [...((j[key] as List?) ?? const []).cast<Json>()];
    return Snapshot(
      seq: (j['seq'] as num?)?.toInt() ?? 0,
      records: {
        Collections.notes: list('notes'),
        Collections.items: list('items'),
        Collections.members: list('members'),
        Collections.noteState: list('state'),
        Collections.labels: list('labels'),
        Collections.attachments: list('attachments'),
      },
    );
  }
}

String encodeJson(Object? v) => jsonEncode(v);
Object? decodeJson(String s) => jsonDecode(s);

/// A MIME type from a file name, for showing a file before the server has
/// sniffed it.
String guessType(String name) {
  final ext = name.contains('.') ? name.split('.').last.toLowerCase() : '';
  return switch (ext) {
    'jpg' || 'jpeg' => 'image/jpeg',
    'png' => 'image/png',
    'gif' => 'image/gif',
    'webp' => 'image/webp',
    'heic' => 'image/heic',
    'avif' => 'image/avif',
    'bmp' => 'image/bmp',
    'mp4' || 'm4v' => 'video/mp4',
    'mov' => 'video/quicktime',
    'webm' => 'video/webm',
    'mkv' => 'video/x-matroska',
    '3gp' => 'video/3gpp',
    'avi' => 'video/x-msvideo',
    'mp3' => 'audio/mpeg',
    'm4a' || 'aac' => 'audio/mp4',
    'ogg' || 'oga' || 'opus' => 'audio/ogg',
    'weba' => 'audio/webm',
    'wav' => 'audio/wav',
    'flac' => 'audio/flac',
    'pdf' => 'application/pdf',
    _ => 'application/octet-stream',
  };
}

/// One place a search found a note: [source] is what it was found in
/// (title, body, items, link, ocr, caption, transcript, semantic).
typedef SearchMatch = ({String source, String snippet, String attachment});

/// One answer to a search, as GET /api/chit/search gives it. [mode] says
/// who answered and how: `hybrid` or `lexical` (the server), `local` (only
/// this device's own search ran). [degraded] means the answer covers less
/// than it should, and [reason] why.
final class SearchAnswer {
  SearchAnswer({
    required this.matches,
    required this.mode,
    this.degraded = false,
    this.reason = '',
    this.missing = const [],
  }) : found = Set.unmodifiable(matches.keys);

  /// Where each found note matched, by note, in the server's order (best
  /// first).
  final Map<String, List<SearchMatch>> matches;

  /// The notes found. One set for the answer's life, so a view built from
  /// it can tell by identity that nothing changed.
  final Set<String> found;
  final String mode;
  final bool degraded;
  final String reason;
  final List<String> missing;

  static const _localMissing = ['link', 'ocr', 'caption', 'transcript', 'semantic'];

  /// The server couldn't be asked, for [reason] (`offline`, or
  /// `unreachable` when the app is online but the request failed): what
  /// shows is this device's own search and nothing more.
  factory SearchAnswer.local(String reason) =>
      SearchAnswer(matches: const {}, mode: 'local', degraded: true, reason: reason, missing: _localMissing);

  /// A server from before search: the device's own search is all there
  /// is, and nothing is missing from what that server offers.
  factory SearchAnswer.unsupported() => SearchAnswer(matches: const {}, mode: 'local');

  factory SearchAnswer.fromJson(Json j) => SearchAnswer(
    matches: {
      for (final r in (j['results'] as List? ?? const []).cast<Map>())
        r['note_id'] as String? ?? '': [
          for (final m in (r['matches'] as List? ?? const []).cast<Map>())
            (
              source: m['source'] as String? ?? '',
              snippet: m['snippet'] as String? ?? '',
              attachment: m['attachment'] as String? ?? '',
            ),
        ],
    },
    mode: j['mode'] as String? ?? 'lexical',
    degraded: j['degraded'] as bool? ?? false,
    reason: j['degraded_reason'] as String? ?? '',
    missing: [...(j['missing'] as List? ?? const []).cast<String>()],
  );

  /// Why [note] was found, when its card won't show it: the words were in a
  /// picture or said in a video, on a linked page, or weren't there at all
  /// and only the meaning matched. Null when the note wasn't found by the
  /// server, or matched in its own title, text or items, which the card
  /// shows. [label] is a word or two for a mark on the card; [detail] is
  /// the words around the match, when there are any.
  ({String label, String detail})? why(String note) {
    final list = matches[note];
    if (list == null || list.isEmpty) return null;
    const onCard = {'title', 'body', 'items'};
    if (list.any((m) => onCard.contains(m.source))) return null;
    final m = list.firstWhere((m) => m.source != 'semantic', orElse: () => list.first);
    final label = switch (m.source) {
      'ocr' => 'In a picture',
      'caption' => 'In a picture',
      'transcript' => 'Said in a recording',
      'link' => 'On a linked page',
      _ => 'Related',
    };
    return (label: label, detail: m.snippet);
  }

  /// What to tell the person when the answer is less than a full one, or
  /// null when there is nothing to say.
  String? get notice => switch ((mode, degraded, reason)) {
    (_, false, _) => null,
    ('local', _, 'offline') => 'Offline. Searching note text on this device only.',
    ('local', _, _) => "Can't reach the server. Searching note text on this device only.",
    _ => 'Keyword search only right now.',
  };
}

/// How well a note fits one of the caller's existing labels.
typedef SuggestionScore = ({String label, double probability});

/// A label the server suggests for one of the caller's notes: either [label]
/// (an existing label id) or [name] (a new label to create). Never both.
/// [others] are other existing labels that might fit, best first.
final class LabelSuggestion {
  const LabelSuggestion({
    required this.id,
    required this.note,
    this.label = '',
    this.name = '',
    this.probability = 0,
    this.others = const [],
    this.status = 'pending',
    this.created = '',
  });

  final String id;
  final String note;
  final String label;
  final String name;
  final double probability;
  final List<SuggestionScore> others;
  final String status;
  final String created;

  /// True when the suggestion proposes creating a brand-new label.
  bool get isNew => label.isEmpty && name.isNotEmpty;

  /// True when accepting this suggestion will create a new label given
  /// [labels] (false if a label with the same name already exists, e.g.
  /// because the person just accepted the same new-label offer on another note).
  bool isNewFor(Iterable<Label> labels) {
    if (!isNew) return false;
    final want = name.trim().toLowerCase();
    for (final l in labels) {
      if (!l.deleted && l.name.trim().toLowerCase() == want) return false;
    }
    return true;
  }

  /// The label name to display: resolves [label] against [labels], or uses
  /// [name] for a new label. Null when [label] refers to a deleted label or
  /// neither is set.
  String? resolveName(Iterable<Label> labels) {
    if (label.isNotEmpty) {
      for (final l in labels) {
        if (l.id == label && !l.deleted && l.name.isNotEmpty) return l.name;
      }
      return null;
    }
    final clean = name.trim();
    return clean.isEmpty ? null : clean;
  }

  /// Alternative label ids for the top of the label picker, best first.
  List<String> get otherLabelIds => [
    for (final o in others)
      if (o.label.isNotEmpty) o.label,
  ];

  factory LabelSuggestion.fromJson(Json j) => LabelSuggestion(
    id: j['id'] as String? ?? '',
    note: j['note'] as String? ?? '',
    label: j['label'] as String? ?? '',
    name: j['name'] as String? ?? '',
    probability: (j['probability'] as num?)?.toDouble() ?? 0,
    others: List.unmodifiable([
      for (final o in (j['others'] as List? ?? const []).cast<Map>())
        (label: o['label'] as String? ?? '', probability: (o['probability'] as num?)?.toDouble() ?? 0),
    ]),
    status: j['status'] as String? ?? 'pending',
    created: j['created'] as String? ?? '',
  );

  @override
  bool operator ==(Object other) =>
      other is LabelSuggestion &&
      other.id == id &&
      other.note == note &&
      other.label == label &&
      other.name == name &&
      other.status == status &&
      other.others.length == others.length;

  @override
  int get hashCode => Object.hash(id, note, label, name, status, others.length);
}

/// The caller's pending label suggestions and whether this server offers them.
/// When [available] is false (the server has no AI key), the feature stays
/// hidden everywhere.
final class SuggestionsState {
  const SuggestionsState({
    required this.available,
    required this.enabled,
    required this.byNote,
  });

  static const unavailable = SuggestionsState(available: false, enabled: false, byNote: {});

  final bool available;
  final bool enabled;

  /// Pending suggestions keyed by note id.
  final Map<String, LabelSuggestion> byNote;

  factory SuggestionsState.fromJson(Json j) {
    final available = j['available'] == true;
    final enabled = j['enabled'] == true;
    final map = <String, LabelSuggestion>{};
    if (available && enabled) {
      for (final raw in (j['suggestions'] as List? ?? const []).cast<Map>()) {
        final s = LabelSuggestion.fromJson(raw.cast<String, Object?>());
        if (s.note.isNotEmpty && s.status == 'pending' && !map.containsKey(s.note)) {
          map[s.note] = s;
        }
      }
    }
    return SuggestionsState(available: available, enabled: enabled, byNote: Map.unmodifiable(map));
  }

  /// Returns a copy with [s] added (or replaced for its note).
  SuggestionsState withSuggestion(LabelSuggestion s) {
    if (s.note.isEmpty || s.status != 'pending') return this;
    final next = Map<String, LabelSuggestion>.of(byNote)..[s.note] = s;
    return SuggestionsState(available: true, enabled: true, byNote: Map.unmodifiable(next));
  }

  /// Returns a copy without the suggestion with [id].
  SuggestionsState withoutId(String id) {
    if (!byNote.values.any((s) => s.id == id)) return this;
    final next = {
      for (final MapEntry(:key, :value) in byNote.entries)
        if (value.id != id) key: value,
    };
    return SuggestionsState(available: available, enabled: enabled, byNote: Map.unmodifiable(next));
  }

  /// Returns a copy with [enabled] updated (clearing pending suggestions when
  /// turned off).
  SuggestionsState withEnabled(bool nextEnabled) => SuggestionsState(
    available: available,
    enabled: nextEnabled,
    byNote: nextEnabled ? byNote : const {},
  );
}
