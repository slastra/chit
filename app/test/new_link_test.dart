import 'dart:async';

import 'package:chit/ui/create.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  /// A board stand-in with a button that starts a Link note, and a
  /// clipboard that answers with [clip] (never, when null).
  Future<void> start(WidgetTester tester, {Completer<Object?>? clip}) async {
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.getData') return (clip ?? Completer<Object?>()).future;
      return null;
    });
    addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) =>
              TextButton(onPressed: () => startNote(context, NewKind.link), child: const Text('Link')),
        ),
      ),
    );
    await tester.tap(find.text('Link'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
  }

  testWidgets('Link asks at once, whatever the clipboard is doing', (tester) async {
    await start(tester);
    expect(find.text('Save a link'), findsOneWidget);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, isEmpty);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.pump(const Duration(seconds: 2)); // past the clipboard's wait
    expect(find.text('Save a link'), findsNothing);
  });

  testWidgets('a link on the clipboard fills it in when it comes', (tester) async {
    final clip = Completer<Object?>();
    await start(tester, clip: clip);
    clip.complete({'text': 'https://go.dev/blog'});
    await tester.pump();
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, 'https://go.dev/blog');
  });
}
