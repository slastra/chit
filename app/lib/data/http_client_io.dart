import 'package:http/http.dart' as http;

http.Client makeHttpClient() => http.Client();

/// Web only: native builds read each piece from the file themselves.
Future<({int status, String body})> sendStoredPiece(
  Uri url,
  Map<String, String> headers, {
  required String stored,
  required int start,
  required int end,
  void Function(int sent)? onProgress,
  Duration timeout = const Duration(minutes: 3),
}) => throw UnsupportedError('only on the web');
