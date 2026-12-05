import 'dart:async';
import 'dart:convert';

import 'package:http/http.dart' as http;

import '../core/protocol.dart';
import 'http_client.dart';
import 'upload_body.dart';

/// The server said the session is gone (expired or revoked).
final class Unauthorized implements Exception {
  const Unauthorized();
  @override
  String toString() => 'not signed in, or the session expired';
}

/// An error answer from the server.
final class ApiError implements Exception {
  const ApiError(this.status, this.message);
  final int status;
  final String message;
  @override
  String toString() => message;
}

/// One event on the change stream.
sealed class StreamEvent {
  const StreamEvent(this.seq);
  final int seq;
}

final class ChangeEvent extends StreamEvent {
  const ChangeEvent(super.seq, this.change);
  final Change change;
}

/// The server accepted the stream: the connection is live.
final class OpenEvent extends StreamEvent {
  const OpenEvent() : super(0);
}

/// The cursor moved past rows this reader cannot see; nothing to apply.
final class CursorEvent extends StreamEvent {
  const CursorEvent(super.seq);
}

/// Someone's device has a note open (typing in it, if [editing]), or has
/// left it ([gone]). Not in the log: it moves no cursor.
final class PresenceEvent extends StreamEvent {
  const PresenceEvent({
    required this.note,
    required this.user,
    required this.device,
    required this.editing,
    required this.gone,
  }) : super(0);
  final String note;
  final String user;
  final String device;
  final bool editing;
  final bool gone;
}

/// The server suggested a label for one of this person's notes. Not in the
/// log: it moves no cursor.
final class SuggestionEvent extends StreamEvent {
  const SuggestionEvent(this.suggestion) : super(0);
  final LabelSuggestion suggestion;
}

/// A pending invite, as its inviter sees it.
final class Invite {
  const Invite({required this.id, required this.email, required this.note, required this.role, required this.expires});
  final String id;
  final String email;
  final String note;
  final String role;
  final String expires;

  factory Invite.fromJson(Json j) => Invite(
    id: j['id'] as String? ?? '',
    email: j['email'] as String? ?? '',
    note: j['note'] as String? ?? '',
    role: j['role'] as String? ?? 'editor',
    expires: j['expires'] as String? ?? '',
  );
}

/// What inviting someone did: a link to pass on (and whether the server
/// emailed it), or, when the email already had an account, that account.
final class InviteResult {
  const InviteResult({
    required this.link,
    required this.emailed,
    required this.existing,
    required this.user,
    this.invite,
  });
  final String link;
  final bool emailed;
  final bool existing;
  final String user;
  final Invite? invite;

  factory InviteResult.fromJson(Json j) => InviteResult(
    link: j['link'] as String? ?? '',
    emailed: j['emailed'] as bool? ?? false,
    existing: j['existing'] as bool? ?? false,
    user: j['user'] as String? ?? '',
    invite: j['invite'] is Map ? Invite.fromJson((j['invite'] as Map).cast()) : null,
  );
}

/// An invite as its link shows it, before joining.
final class InviteLookup {
  const InviteLookup({required this.email, required this.inviter, required this.note});
  final String email;
  final String inviter;

  /// The title of the note that comes with it, if any.
  final String note;

  factory InviteLookup.fromJson(Json j) => InviteLookup(
    email: j['email'] as String? ?? '',
    inviter: j['inviter'] as String? ?? '',
    note: j['note'] as String? ?? '',
  );
}

/// chit-server's REST and SSE routes (docs/design.md). PocketBase handles
/// accounts; everything note-shaped goes through /api/chit.
final class ChitApi {
  ChitApi({required String server, this.token = '', this.device = '', http.Client? client})
    : server = server.replaceAll(RegExp(r'/+$'), ''),
      _http = client ?? makeHttpClient();

  final String server;
  String token;
  final String device;
  final http.Client _http;

  Map<String, String> get _headers => {
    if (token.isNotEmpty) 'Authorization': token,
    if (device.isNotEmpty) 'X-Chit-Device': device,
  };

  /// [asDevice] false sends no device id, so the change comes back on this
  /// device's own feed (the server leaves a device's own edits out, which
  /// suits edits already applied here, not a share made on the server).
  Future<Object?> _send(String method, String path, {Object? body, bool asDevice = true}) async {
    final req = http.Request(method, Uri.parse('$server$path'))..headers.addAll(_headers);
    if (!asDevice) req.headers.remove('X-Chit-Device');
    if (body != null) {
      req.headers['Content-Type'] = 'application/json';
      req.body = jsonEncode(body);
    }
    final resp = await http.Response.fromStream(await _http.send(req).timeout(const Duration(seconds: 30)));
    return _decode(resp.statusCode, resp.body);
  }

  static Object? _decode(int status, String body) {
    if (status == 401) throw const Unauthorized();
    Object? json;
    try {
      json = body.isEmpty ? null : jsonDecode(body);
    } on FormatException {
      json = null;
    }
    if (status >= 300) {
      final message = json is Map ? json['message'] as String? : null;
      throw ApiError(status, message ?? 'the server answered $status');
    }
    return json;
  }

  /// Signs in; returns the token and the account.
  Future<({String token, Person user})> login(String email, String password) async {
    try {
      final j = await _send(
        'POST',
        '/api/collections/users/auth-with-password',
        body: {'identity': email, 'password': password},
      ) as Json;
      return (token: j['token']! as String, user: Person.fromJson((j['record']! as Map).cast()));
    } on ApiError catch (e) {
      if (e.status == 400) throw const ApiError(400, 'Wrong email or password.');
      rethrow;
    }
  }

  /// Trades the token for a fresh one.
  Future<({String token, Person user})> refresh() async {
    final j = await _send('POST', '/api/collections/users/auth-refresh') as Json;
    return (token: j['token']! as String, user: Person.fromJson((j['record']! as Map).cast()));
  }

  /// Trades the token for a fresh one when it has under three days left
  /// (PocketBase's tokens last two weeks), and keeps the new one. Returns
  /// it, or null when it was not due. Throws [Unauthorized] when the
  /// server no longer takes it.
  Future<String?> refreshIfDue() async {
    final exp = tokenExpiry(token);
    if (exp == null || exp.difference(DateTime.now()) > const Duration(days: 3)) return null;
    final r = await refresh();
    token = r.token;
    return r.token;
  }

  /// When the token expires, read from its claims (unverified; the server
  /// checks the signature).
  static DateTime? tokenExpiry(String token) {
    final parts = token.split('.');
    if (parts.length != 3) return null;
    try {
      final claims = jsonDecode(utf8.decode(base64Url.decode(base64Url.normalize(parts[1])))) as Map;
      final exp = (claims['exp'] as num?)?.toInt();
      return exp == null ? null : DateTime.fromMillisecondsSinceEpoch(exp * 1000);
    } on FormatException {
      return null;
    }
  }

  Future<List<Person>> people() async {
    final j = await _send('GET', '/api/collections/users/records?perPage=500&sort=name&fields=id,name,email') as Json;
    return [for (final p in (j['items'] as List? ?? const [])) Person.fromJson((p as Map).cast())];
  }

  /// Bytes per piece of an upload: a slow uplink finishes one well inside
  /// a proxy's one-minute limit (docs/design.md, Attachments).
  static const uploadPiece = 4 << 20;

  /// Uploads a queued file to [note] as attachment [id] (client-made, so a
  /// retry after a lost answer is harmless), a piece at a time. An upload
  /// the server holds part of carries on from there, and a piece that fails
  /// is tried again from wherever the server says it got to. [onProgress]
  /// hears the bytes sent so far.
  Future<({int seq, Json attachment})> upload(
    String note,
    String id,
    String name,
    UploadBody body, {
    void Function(int sent)? onProgress,
    Duration retryDelay = const Duration(seconds: 2),
  }) async {
    Future<_UploadState> start() async => _UploadState(
      await _send('POST', '/api/chit/notes/$note/uploads', body: {'id': id, 'name': name, 'size': body.length}) as Json,
    );
    var state = await start();
    var failed = 0;
    while (state.attachment == null) {
      final from = state.offset;
      onProgress?.call(from);
      final to = from + uploadPiece < body.length ? from + uploadPiece : body.length;
      try {
        state = await _sendPiece(id, body, from, to, (n) => onProgress?.call(from + n));
        failed = 0;
        continue;
      } on Unauthorized {
        rethrow;
      } on ApiError catch (e) {
        // 404: the server dropped it; start over. Other refusals are final.
        if (e.status != 404 && e.status < 500 && e.status != 408 && e.status != 429) rethrow;
        if (++failed >= _pieceTries) rethrow;
      } catch (_) {
        // cut off, timed out, offline
        if (++failed >= _pieceTries) rethrow;
      }
      await Future<void>.delayed(retryDelay * failed);
      state = await start(); // where did it get to?
    }
    onProgress?.call(body.length);
    return (seq: state.seq, attachment: state.attachment!);
  }

  /// How many times in a row a piece may fail before [upload] gives up (the
  /// sync engine tries again later, from where it got to).
  static const _pieceTries = 4;

  Future<_UploadState> _sendPiece(
    String id,
    UploadBody body,
    int from,
    int to,
    void Function(int sent) onProgress,
  ) async {
    final url = Uri.parse('$server/api/chit/uploads/$id');
    final headers = {..._headers, 'Upload-Offset': '$from', 'Content-Type': 'application/octet-stream'};
    // 4 MB at 1 Mbps is half a minute; the last piece also waits for the
    // server to store the file (and read a video)
    const timeout = Duration(minutes: 3);
    final ({int status, String body}) r;
    if (body.read case final read?) {
      var sent = 0;
      final req =
          _PieceRequest(
              url,
              read(from, to).map((chunk) {
                sent += chunk.length;
                onProgress(sent);
                return chunk;
              }),
            )
            ..headers.addAll(headers)
            ..contentLength = to - from;
      final resp = await http.Response.fromStream(await _http.send(req).timeout(timeout));
      r = (status: resp.statusCode, body: resp.body);
    } else {
      r = await sendStoredPiece(
        url,
        headers,
        stored: body.stored!,
        start: from,
        end: to,
        onProgress: onProgress,
        timeout: timeout,
      );
    }
    // 409: the server holds a different amount; its answer says where to go on
    if (r.status == 409) return _UploadState(jsonDecode(r.body) as Json);
    return _UploadState(_decode(r.status, r.body)! as Json);
  }

  /// Says this device has [note] open (and whether it is typing in it), or
  /// that it has left it. The server forgets it 40 seconds after the last
  /// word, so a device with a note open says so every 15.
  Future<void> presence(String note, {bool editing = false, bool gone = false}) async {
    await _send('POST', '/api/chit/presence', body: {'note': note, 'editing': editing, 'gone': gone});
  }

  /// A short-lived token for downloading protected files.
  Future<String> fileToken() async => ((await _send('POST', '/api/files/token'))! as Json)['token']! as String;

  /// Where to download [a] (or one of its thumbnails, images only:
  /// "320x320" or "1080x0"), or a video's [poster], with a file token. The request needs no other
  /// credentials.
  Uri fileUrl(Attachment a, String fileToken, {String? thumb, bool poster = false}) =>
      Uri.parse('$server${poster ? a.posterPath : a.path}')
          .replace(queryParameters: {'token': fileToken, 'thumb': ?thumb});

  /// What the server read from [link]'s page, or null when the page has
  /// nothing to show (the server answers 404).
  Future<LinkPreview?> preview(Uri link) async {
    try {
      final j = await _send('GET', '/api/chit/preview?url=${Uri.encodeQueryComponent(link.toString())}');
      return LinkPreview((j! as Map).cast());
    } on ApiError catch (e) {
      if (e.status == 404) return null;
      rethrow;
    }
  }

  /// The notes the server finds for [query], best first.
  Future<SearchAnswer> search(String query) async => SearchAnswer.fromJson(
    ((await _send('GET', '/api/chit/search?q=${Uri.encodeQueryComponent(query)}'))! as Map).cast(),
  );

  /// Pending label suggestions for this account, and whether the server
  /// offers them.
  Future<SuggestionsState> suggestions() async =>
      SuggestionsState.fromJson(((await _send('GET', '/api/chit/suggestions'))! as Map).cast());

  /// Records what the user did with a label suggestion ("accepted" or
  /// "dismissed"), and the [label] id chosen when accepted.
  Future<void> answerSuggestion(String id, {required String status, String label = ''}) async {
    await _send(
      'POST',
      '/api/chit/suggestions/$id',
      body: {'status': status, if (label.isNotEmpty) 'label': label},
    );
  }

  /// Turns label suggestions on or off for this account.
  Future<void> setSuggestionsEnabled(bool enabled) async {
    await _send('POST', '/api/chit/suggestions/settings', body: {'enabled': enabled});
  }

  /// Where a preview's picture is: public, no token. [thumb] is "160x160"
  /// or "640x0".
  Uri previewImageUrl(LinkPreview p, {String? thumb}) =>
      Uri.parse('$server${p.image}').replace(queryParameters: {'thumb': ?thumb});

  /// The body of a GET as it arrives.
  Future<Stream<List<int>>> download(Uri url) async {
    final resp = await _http.send(http.Request('GET', url)).timeout(const Duration(seconds: 30));
    if (resp.statusCode >= 300) {
      final body = await resp.stream.bytesToString();
      _decode(resp.statusCode, body);
    }
    return resp.stream;
  }

  /// Changes since [since], a page at a time: [more] when the page was
  /// full (ask again from [seq]).
  Future<({List<Change> changes, int seq, bool more})> changes(int since) async {
    final j = (await _send('GET', '/api/chit/changes?since=$since'))! as Json;
    return (
      changes: [for (final c in (j['changes'] as List? ?? const [])) Change.fromJson((c as Map).cast())],
      seq: (j['seq'] as num?)?.toInt() ?? since,
      more: j['more'] == true,
    );
  }

  Future<Snapshot> snapshot() async => Snapshot.fromJson((await _send('GET', '/api/chit/snapshot'))! as Json);

  Future<({int seq, List<OpResult> results})> ops(List<Op> ops) async {
    final j = await _send(
      'POST',
      '/api/chit/ops',
      body: {
        'device': device,
        'ops': [for (final o in ops) o.toJson()],
      },
    ) as Json;
    return (
      seq: (j['seq'] as num?)?.toInt() ?? 0,
      results: [for (final r in (j['results'] as List? ?? const [])) opResultFromJson((r as Map).cast())],
    );
  }

  Future<int> share(String note, String user, {String role = 'editor'}) async =>
      ((await _send('POST', '/api/chit/notes/$note/members', body: {'user': user, 'role': role}, asDevice: false)
                  as Json)['seq']
              as num?)
          ?.toInt() ??
      0;

  Future<void> unshare(String note, String user) =>
      _send('DELETE', '/api/chit/notes/$note/members/$user', asDevice: false);

  /// Invites [email] to the server, sharing [note] with them once they join
  /// (or at once, when the email already has an account: no device id, so
  /// that share comes back here too).
  Future<InviteResult> invite(String email, {String note = '', String role = 'editor'}) async => InviteResult.fromJson(
    await _send(
      'POST',
      '/api/chit/invites',
      body: {'email': email, if (note.isNotEmpty) 'note': note, 'role': role},
      asDevice: false,
    ) as Json,
  );

  /// The invites this account has out.
  Future<List<Invite>> invites() async => [
    for (final j in (await _send('GET', '/api/chit/invites') as List? ?? const [])) Invite.fromJson((j as Map).cast()),
  ];

  Future<void> cancelInvite(String id) => _send('DELETE', '/api/chit/invites/$id');

  /// The invite behind a link's token; signed out is fine.
  Future<InviteLookup> lookupInvite(String token) async =>
      InviteLookup.fromJson(await _send('GET', '/api/chit/join/${Uri.encodeComponent(token)}') as Json);

  /// Makes the account an invite is for and signs it in.
  Future<({String token, Person user})> join(String token, String name, String password) async {
    final j = await _send(
      'POST',
      '/api/chit/join/${Uri.encodeComponent(token)}',
      body: {'name': name, 'password': password},
    ) as Json;
    return (token: j['token']! as String, user: Person.fromJson((j['record']! as Map).cast()));
  }

  /// Emails [email] a link to choose a new password, if it has an account.
  /// The answer is the same either way, so it says nothing about who is
  /// signed up; a server that can't send mail answers 503.
  Future<void> requestPasswordReset(String email) async {
    await _send('POST', '/api/collections/users/request-password-reset', body: {'email': email}, asDevice: false);
  }

  /// Sets a new password with a reset link's [token]. Every device signed
  /// in to the account is signed out.
  Future<void> confirmPasswordReset(String token, String password) async {
    await _send(
      'POST',
      '/api/collections/users/confirm-password-reset',
      body: {'token': token, 'password': password, 'passwordConfirm': password},
      asDevice: false,
    );
  }

  /// Changes [user]'s password, given the [current] one. The server then
  /// refuses every token it issued for the account, this one included.
  Future<void> changePassword(String user, String current, String next) async {
    try {
      await _send(
        'PATCH',
        '/api/collections/users/records/$user',
        body: {'oldPassword': current, 'password': next, 'passwordConfirm': next},
        asDevice: false,
      );
    } on ApiError catch (e) {
      // the one thing the form doesn't check itself
      if (e.status == 400) throw const ApiError(400, 'That isn’t your current password.');
      rethrow;
    }
  }

  /// Follows the change stream from [since] until the connection ends (the
  /// caller reconnects) or the subscription is cancelled, which closes the
  /// connection. One that stays silent for two missed pings counts as dead.
  Stream<StreamEvent> stream(int since) async* {
    final req = http.Request('GET', Uri.parse('$server/api/chit/stream?since=$since'))
      ..headers.addAll(_headers)
      ..headers['Accept'] = 'text/event-stream';
    if (since > 0) req.headers['Last-Event-ID'] = '$since';
    final resp = await _http.send(req);
    if (resp.statusCode == 401) throw const Unauthorized();
    if (resp.statusCode != 200) throw ApiError(resp.statusCode, 'stream: ${resp.reasonPhrase}');
    yield const OpenEvent();

    const silence = Duration(minutes: 2, seconds: 10);
    final lines = resp.stream.transform(utf8.decoder).transform(const LineSplitter()).timeout(silence);
    var id = '', event = '';
    final data = StringBuffer();
    await for (final line in lines) {
      if (line.isEmpty) {
        final seq = int.tryParse(id);
        if (event == 'change' && data.isNotEmpty) {
          final change = Change.fromJson((jsonDecode(data.toString()) as Map).cast());
          yield ChangeEvent(seq ?? change.seq, change);
        } else if (event == 'presence' && data.isNotEmpty) {
          final j = (jsonDecode(data.toString()) as Map).cast<String, Object?>();
          yield PresenceEvent(
            note: j['note'] as String? ?? '',
            user: j['user'] as String? ?? '',
            device: j['device'] as String? ?? '',
            editing: j['editing'] == true,
            gone: j['gone'] == true,
          );
        } else if (event == 'suggestion' && data.isNotEmpty) {
          final j = (jsonDecode(data.toString()) as Map).cast<String, Object?>();
          yield SuggestionEvent(LabelSuggestion.fromJson(j));
        } else if (seq != null) {
          yield CursorEvent(seq);
        }
        id = event = '';
        data.clear();
      } else if (line.startsWith(':')) {
        continue; // ping
      } else if (line.startsWith('id:')) {
        id = line.substring(3).trim();
      } else if (line.startsWith('event:')) {
        event = line.substring(6).trim();
      } else if (line.startsWith('data:')) {
        data.write(line.substring(5).trimLeft());
      }
    }
  }

  void close() => _http.close();
}

/// Where a chunked upload stands: [offset] bytes are on the server; once the
/// last piece lands, [attachment] is the file and [seq] its feed position.
extension type _UploadState(Json j) {
  int get offset => (j['offset'] as num?)?.toInt() ?? 0;
  int get seq => (j['seq'] as num?)?.toInt() ?? 0;
  Json? get attachment => (j['attachment'] as Map?)?.cast<String, Object?>();
}

/// A PATCH whose body is read as the connection takes it, so progress
/// follows the network rather than the disk.
final class _PieceRequest extends http.BaseRequest {
  _PieceRequest(Uri url, this._body) : super('PATCH', url);
  final Stream<List<int>> _body;

  @override
  http.ByteStream finalize() {
    super.finalize();
    return http.ByteStream(_body);
  }
}
