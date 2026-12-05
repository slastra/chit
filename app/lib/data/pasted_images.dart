// Images on the clipboard, pasted into a note. Each platform hands them over
// its own way: Android through the activity's clipboard, the Linux desk
// through wl-paste (Flutter's own clipboard is text only), and the web only
// inside a paste event.
export 'pasted_images_io.dart' if (dart.library.js_interop) 'pasted_images_web.dart';

/// What a pasted image is called on its note: "Pasted image 2026-12-04
/// 14.05.09.png".
String pastedImageName(String mime, [DateTime? at]) {
  final now = at ?? DateTime.now();
  String two(int n) => n.toString().padLeft(2, '0');
  final ext = switch (mime) {
    'image/jpeg' => 'jpg',
    'image/svg+xml' => 'svg',
    _ when mime.startsWith('image/') => mime.substring('image/'.length).split(';').first,
    _ => 'png',
  };
  return 'Pasted image ${now.year}-${two(now.month)}-${two(now.day)} '
      '${two(now.hour)}.${two(now.minute)}.${two(now.second)}.$ext';
}
