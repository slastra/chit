import 'dart:js_interop';

@JS('document')
external _Document get _document;

extension type _Document._(JSObject _) implements JSObject {
  external _Element? getElementById(String id);
}

extension type _Element._(JSObject _) implements JSObject {
  external void remove();
}

/// Takes index.html's launch screen out of the page (and out of what a
/// screen reader reads) once the app covers it.
void removeLaunchScreen() => _document.getElementById('launch')?.remove();
