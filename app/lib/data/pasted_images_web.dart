import 'dart:js_interop';
import 'dart:typed_data';

import 'package:web/web.dart' as web;

import 'pasted_images.dart' show pastedImageName;

typedef PastedImage = ({String name, Uint8List bytes});

/// A page can't read an image off the clipboard unasked: it comes in a
/// paste event, see [listenForPastedImages].
Future<PastedImage?> clipboardImage({bool textWins = false}) async => null;

Future<bool> clipboardHasImage() async => false;

/// Calls [onImage] for each image pasted anywhere in the page (Ctrl+V, or
/// the browser's own Paste). Plain text on the clipboard wins, as it does in
/// a text field. Returns what stops listening.
void Function() listenForPastedImages(void Function(PastedImage image) onImage) {
  final listener = ((web.ClipboardEvent e) {
    final data = e.clipboardData;
    if (data == null) return;
    final types = data.types.toDart.map((t) => t.toDart);
    if (types.contains('text/plain')) return;
    final files = data.files;
    for (var i = 0; i < files.length; i++) {
      final f = files.item(i);
      if (f == null || !f.type.startsWith('image/')) continue;
      final type = f.type;
      f.arrayBuffer().toDart.then((b) => onImage((name: pastedImageName(type), bytes: b.toDart.asUint8List())));
    }
  }).toJS;
  web.document.addEventListener('paste', listener);
  return () => web.document.removeEventListener('paste', listener);
}
