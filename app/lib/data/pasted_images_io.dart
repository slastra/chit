import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'pasted_images.dart' show pastedImageName;

typedef PastedImage = ({String name, Uint8List bytes});

const _channel = MethodChannel('chit/clipboard');

bool get _android => defaultTargetPlatform == TargetPlatform.android;
bool get _wayland => defaultTargetPlatform == TargetPlatform.linux && Platform.environment['WAYLAND_DISPLAY'] != null;

/// The image on the clipboard, if it holds one. With [textWins] (a Ctrl+V,
/// which a text field also takes) it gives way to plain text on the
/// clipboard, so pasting text never attaches a picture too.
Future<PastedImage?> clipboardImage({bool textWins = false}) async {
  if (_android) {
    try {
      final r = await _channel.invokeMapMethod<String, Object?>('image', {'textWins': textWins});
      final bytes = r?['bytes'];
      if (bytes is! Uint8List) return null;
      return (name: pastedImageName(r!['mime'] as String? ?? 'image/png'), bytes: bytes);
    } on PlatformException {
      return null;
    } on MissingPluginException {
      return null;
    }
  }
  if (!_wayland) return null;
  final offered = await _waylandTypes();
  if (offered == null) return null;
  if (textWins && offered.any((t) => t == 'text/plain' || t.startsWith('text/plain;') || t == 'UTF8_STRING')) {
    return null;
  }
  final type = _pickImageType(offered);
  if (type.isEmpty) return null;
  try {
    final r = await Process.run('wl-paste', ['--no-newline', '--type', type], stdoutEncoding: null);
    if (r.exitCode != 0) return null;
    return (name: pastedImageName(type), bytes: Uint8List.fromList(r.stdout as List<int>));
  } on ProcessException {
    return null;
  }
}

/// Whether the clipboard holds an image, without reading it (Android says
/// nothing about an app looking).
Future<bool> clipboardHasImage() async {
  if (_android) {
    try {
      return await _channel.invokeMethod<bool>('hasImage') ?? false;
    } on PlatformException {
      return false;
    } on MissingPluginException {
      return false;
    }
  }
  if (!_wayland) return false;
  return _pickImageType(await _waylandTypes() ?? const []).isNotEmpty;
}

/// Prefers raster formats that Chit renders as images over SVG/BMP.
String _pickImageType(List<String> offered) {
  for (final preferred in const ['image/png', 'image/jpeg', 'image/webp', 'image/gif']) {
    if (offered.contains(preferred)) return preferred;
  }
  return offered.firstWhere((t) => t.startsWith('image/') && t != 'image/svg+xml', orElse: () => '');
}

/// What the Wayland clipboard offers; null without wl-paste or a selection.
Future<List<String>?> _waylandTypes() async {
  try {
    final types = await Process.run('wl-paste', ['--list-types']);
    if (types.exitCode != 0) return null;
    return (types.stdout as String).split('\n').map((t) => t.trim()).where((t) => t.isNotEmpty).toList();
  } on ProcessException {
    return null; // no wl-paste
  }
}

/// The web's paste events; native builds read the clipboard instead.
void Function() listenForPastedImages(void Function(PastedImage image) onImage) => () {};
