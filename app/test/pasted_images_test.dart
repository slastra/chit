import 'dart:typed_data';

import 'package:chit/data/pasted_images.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('chit/clipboard');
  final messenger = TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;

  test('a pasted image is named for when, and its type', () {
    final at = DateTime(2026, 12, 4, 14, 5, 9);
    expect(pastedImageName('image/png', at), 'Pasted image 2026-12-04 14.05.09.png');
    expect(pastedImageName('image/jpeg', at), endsWith('.jpg'));
    expect(pastedImageName('image/webp', at), endsWith('.webp'));
    expect(pastedImageName('image/svg+xml', at), endsWith('.svg'));
  });

  group('on Android', () {
    final calls = <MethodCall>[];
    setUp(() {
      debugDefaultTargetPlatformOverride = TargetPlatform.android;
      calls.clear();
    });
    tearDown(() {
      debugDefaultTargetPlatformOverride = null;
      messenger.setMockMethodCallHandler(channel, null);
    });

    test('the clipboard image comes from the activity, named and typed', () async {
      messenger.setMockMethodCallHandler(channel, (call) async {
        calls.add(call);
        return switch (call.method) {
          'hasImage' => true,
          'image' => {'mime': 'image/jpeg', 'bytes': Uint8List.fromList([1, 2, 3])},
          _ => null,
        };
      });
      expect(await clipboardHasImage(), isTrue);
      final img = await clipboardImage(textWins: true);
      expect(img!.bytes, [1, 2, 3]);
      expect(img.name, startsWith('Pasted image '));
      expect(img.name, endsWith('.jpg'));
      expect(calls.last.arguments, {'textWins': true});
    });

    test('nothing to paste, or no answer, is no image', () async {
      messenger.setMockMethodCallHandler(channel, (call) async => null);
      expect(await clipboardHasImage(), isFalse);
      expect(await clipboardImage(), isNull);
      messenger.setMockMethodCallHandler(channel, (call) async => throw PlatformException(code: 'x'));
      expect(await clipboardHasImage(), isFalse);
      expect(await clipboardImage(), isNull);
    });
  });
}
