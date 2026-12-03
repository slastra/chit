import 'dart:async';
import 'dart:js_interop';

import 'package:fetch_client/fetch_client.dart';
import 'package:http/http.dart' as http;
import 'package:web/web.dart' as web;

import 'local_files_web.dart' show storedBlob;

http.Client makeHttpClient() => FetchClient(mode: RequestMode.cors);

/// Posts the Blob kept under [stored] as a multipart upload ("id" and
/// "file"), with XMLHttpRequest: fetch can't report how much of a body has
/// gone, and would read the whole file into memory first. The browser
/// streams the Blob from disk.
Future<({int status, String body})> sendStoredUpload(
  Uri url,
  Map<String, String> headers, {
  required String id,
  required String name,
  required String stored,
  void Function(int sent)? onProgress,
  Duration timeout = const Duration(minutes: 30),
}) async {
  final blob = await storedBlob(stored);
  if (blob == null) throw http.ClientException('the file is no longer on this device', url);
  final form = web.FormData()
    ..append('id', id.toJS)
    ..append('file', blob, name);
  final xhr = web.XMLHttpRequest()..open('POST', url.toString());
  headers.forEach((k, v) => xhr.setRequestHeader(k, v));
  xhr.timeout = timeout.inMilliseconds;
  final c = Completer<({int status, String body})>();
  void fail(String why) {
    if (!c.isCompleted) c.completeError(http.ClientException(why, url));
  }

  xhr.upload.onprogress = ((web.ProgressEvent e) => onProgress?.call(e.loaded)).toJS;
  xhr.onload = ((web.Event _) {
    if (!c.isCompleted) c.complete((status: xhr.status, body: xhr.responseText));
  }).toJS;
  xhr.onerror = ((web.Event _) => fail('the upload was cut off')).toJS;
  xhr.ontimeout = ((web.Event _) => fail('the upload timed out')).toJS;
  xhr.onabort = ((web.Event _) => fail('the upload was stopped')).toJS;
  xhr.send(form);
  return c.future;
}
