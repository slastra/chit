import 'package:http/http.dart' as http;

http.Client makeHttpClient() => http.Client();

/// Web only: native builds stream the file through [http.MultipartRequest].
Future<({int status, String body})> sendStoredUpload(
  Uri url,
  Map<String, String> headers, {
  required String id,
  required String name,
  required String stored,
  void Function(int sent)? onProgress,
  Duration timeout = const Duration(minutes: 30),
}) => throw UnsupportedError('only on the web');
