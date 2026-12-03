import 'dart:async';
import 'dart:js_interop';
import 'dart:typed_data';

import 'package:flutter/painting.dart';
import 'package:web/web.dart' as web;

import 'database.dart';
import 'upload_body.dart';

/// No file system on the web. A queued file is the browser's own File (a
/// Blob) kept in IndexedDB until it uploads: the browser holds it on disk,
/// so a 250 MB video never passes through Dart's memory. The upload row
/// names it `idb:<id>`. Downloads are left to the browser's cache.
const hasFiles = false;

const _prefix = 'idb:';
const _store = 'files';

Future<web.IDBDatabase>? _db;

Future<web.IDBDatabase> _open() => _db ??= () {
  final c = Completer<web.IDBDatabase>();
  final req = web.window.indexedDB.open('chit-uploads', 1);
  req.onupgradeneeded = ((web.Event _) {
    final db = req.result! as web.IDBDatabase;
    if (!db.objectStoreNames.contains(_store)) db.createObjectStore(_store);
  }).toJS;
  req.onsuccess = ((web.Event _) => c.complete(req.result! as web.IDBDatabase)).toJS;
  req.onerror = ((web.Event _) => c.completeError(StateError('IndexedDB: ${req.error?.message}'))).toJS;
  return c.future;
}();

/// Runs one request on the file store and waits for it.
Future<JSAny?> _request(String mode, web.IDBRequest Function(web.IDBObjectStore s) run) async {
  final db = await _open();
  final req = run(db.transaction(_store.toJS, mode).objectStore(_store));
  final c = Completer<JSAny?>();
  req.onsuccess = ((web.Event _) => c.complete(req.result)).toJS;
  req.onerror = ((web.Event _) => c.completeError(StateError('IndexedDB: ${req.error?.message}'))).toJS;
  return c.future;
}

String _id(String key) => key.startsWith(_prefix) ? key.substring(_prefix.length) : key;

/// The Blob kept under [key] (`idb:<id>`), or null when it is gone.
Future<web.Blob?> storedBlob(String key) async {
  final v = await _request('readonly', (s) => s.get(_id(key).toJS));
  return v.isA<web.Blob>() ? v as web.Blob : null;
}

/// Keeps the file being attached as a Blob: from [from], an object URL (the
/// browser picker's, a drop's or a recording's), or from [bytes]. Returns
/// the key the upload row keeps.
Future<String> keepCopy(String id, String name, {String? from, Uint8List? bytes}) async {
  final web.Blob blob;
  if (from != null) {
    final resp = await web.window.fetch(from.toJS).toDart;
    blob = await resp.blob().toDart;
    if (from.startsWith('blob:')) web.URL.revokeObjectURL(from);
  } else {
    blob = web.Blob([(bytes ?? Uint8List(0)).toJS].toJS);
  }
  await _request('readwrite', (s) => s.put(blob, id.toJS));
  return '$_prefix$id';
}

/// The queued file for the upload: a Blob the browser sends itself, or the
/// bytes of a row queued before files went to IndexedDB.
Future<UploadBody> openUpload(Upload u) async {
  final p = u.path;
  if (p != null && p.startsWith(_prefix)) {
    final blob = await storedBlob(p);
    if (blob == null) throw StateError('the file is gone');
    return UploadBody.stored(p, blob.size);
  }
  final b = u.bytes ?? Uint8List(0);
  return UploadBody((start, end) => Stream<List<int>>.value(Uint8List.sublistView(b, start, end)), b.length);
}

final _urls = <String, String>{};

/// Drops the kept Blob once it has landed, or the upload was given up.
Future<void> removeCopy(Upload u) async {
  final p = u.path;
  if (p == null || !p.startsWith(_prefix)) return;
  if (_urls.remove(p) case final url?) web.URL.revokeObjectURL(url);
  await _request('readwrite', (s) => s.delete(_id(p).toJS));
}

/// An object URL for a file still waiting to upload, for showing or
/// playing it here; null when it is not kept (or gone).
Future<String?> localUrl(String local) async {
  if (!local.startsWith(_prefix)) return null;
  if (_urls[local] case final url?) return url;
  final blob = await storedBlob(local);
  if (blob == null) return null;
  return _urls[local] = web.URL.createObjectURL(blob);
}

/// Picks files with the browser's own dialog, as object URLs: nothing is
/// read until it is kept. Empty when the dialog is cancelled.
Future<List<({String name, int size, String url})>> pickBrowserFiles({String accept = '', bool multiple = true}) {
  final input = web.HTMLInputElement()
    ..type = 'file'
    ..accept = accept
    ..multiple = multiple;
  final c = Completer<List<({String name, int size, String url})>>();
  input.onchange = ((web.Event _) {
    final list = input.files;
    c.complete([
      for (var i = 0; i < (list?.length ?? 0); i++)
        if (list!.item(i) case final f?) (name: f.name, size: f.size, url: web.URL.createObjectURL(f)),
    ]);
  }).toJS;
  input.oncancel = ((web.Event _) {
    if (!c.isCompleted) c.complete(const []);
  }).toJS;
  input.click();
  return c.future;
}

Future<String> cachePath(String variant, String id, String name) => throw UnsupportedError('no files on the web');

Future<String?> cached(String path) async => null;

Future<String> saveDownload(String path, Stream<List<int>> bytes) => throw UnsupportedError('no files on the web');

ImageProvider fileImage(String path) => throw UnsupportedError('no files on the web');

Future<void> copyTo(String from, String to) => throw UnsupportedError('no files on the web');

Future<({String name, Uint8List bytes})?> clipboardImage() async => null;

Future<String> recordingPath(String ext) async => '';

Future<int> sizeOf(String path) async => 0;

Future<Uint8List> readBytes(String path) => throw UnsupportedError('no files on the web');
