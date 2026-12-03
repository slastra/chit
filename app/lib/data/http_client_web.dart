import 'dart:async';
import 'dart:js_interop';

import 'package:fetch_client/fetch_client.dart';
import 'package:http/http.dart' as http;
import 'package:web/web.dart' as web;

import 'local_files_web.dart' show storedBlob;

http.Client makeHttpClient() => FetchClient(mode: RequestMode.cors);

/// Sends bytes [start] to [end] of the Blob kept under [stored] as one
/// piece of a chunked upload, with XMLHttpRequest: fetch can't report how
/// much of a body has gone. The browser reads the slice from disk as it
/// sends.
Future<({int status, String body})> sendStoredPiece(
  Uri url,
  Map<String, String> headers, {
  required String stored,
  required int start,
  required int end,
  void Function(int sent)? onProgress,
  Duration timeout = const Duration(minutes: 3),
}) async {
  final blob = await storedBlob(stored);
  if (blob == null) throw http.ClientException('the file is no longer on this device', url);
  final xhr = web.XMLHttpRequest()..open('PATCH', url.toString());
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
  xhr.send(blob.slice(start, end, 'application/octet-stream'));
  return c.future;
}
