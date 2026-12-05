import 'dart:typed_data';
import 'dart:ui' as ui;

import 'package:chit/data/media.dart';
import 'package:chit/drawing/drawing_file.dart';
import 'package:chit/drawing/editor.dart';
import 'package:chit/drawing/model.dart';
import 'package:chit/drawing/preview.dart';
import 'package:chit/drawing/render.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:perfect_freehand/perfect_freehand.dart';

Stroke line(int id, Offset from, Offset to, {int steps = 10, Brush brush = Brush.pen}) => Stroke(
  id: id,
  brush: brush,
  color: 0xFF1A73E8,
  size: 6,
  points: [
    for (var i = 0; i <= steps; i++)
      PointVector(from.dx + (to.dx - from.dx) * i / steps, from.dy + (to.dy - from.dy) * i / steps),
  ],
);

/// A small real PNG, as the engine encodes one.
Future<Uint8List> plainPng(int w, int h) async {
  final rec = ui.PictureRecorder();
  ui.Canvas(rec).drawRect(Rect.fromLTWH(0, 0, w.toDouble(), h.toDouble()), Paint()..color = const Color(0xFF336699));
  final image = await rec.endRecording().toImage(w, h);
  final data = await image.toByteData(format: ui.ImageByteFormat.png);
  image.dispose();
  return data!.buffer.asUint8List();
}

void main() {
  group('model', () {
    test('a drawing goes to JSON and back', () {
      final d = Drawing(height: 1400, paper: Paper.grid)
        ..strokes.addAll([
          line(1, const Offset(10, 10), const Offset(200, 300)),
          Stroke(
            id: 2,
            brush: Brush.highlighter,
            color: 0xFFFBD000,
            size: 24,
            points: const [PointVector(5, 5, 0.25), PointVector(50.04, 60, 0.8)],
          ),
        ]);
      final back = Drawing.fromJson(d.toJson());
      expect(back.height, 1400);
      expect(back.paper, Paper.grid);
      expect(back.strokes, hasLength(2));
      expect(back.strokes[0].points, hasLength(11));
      expect(back.strokes[0].pressured, isFalse);
      expect(back.strokes[1].brush, Brush.highlighter);
      expect(back.strokes[1].pressured, isTrue);
      expect(back.strokes[1].points[1].x, 50, reason: 'to a tenth of a unit');
      expect(back.strokes[1].points[1].pressure, 0.8);
      expect(back.nextId, 3);
    });

    test('the eraser takes what it touches', () {
      final d = Drawing(height: 1000)
        ..strokes.addAll([
          line(1, const Offset(0, 100), const Offset(500, 100)),
          line(2, const Offset(0, 300), const Offset(500, 300)),
        ]);
      expect(d.touching(const Offset(250, 108), 6).map((s) => s.id), [1]);
      expect(d.touching(const Offset(250, 200), 6), isEmpty);
    });

    test('the lasso takes strokes mostly inside it', () {
      final d = Drawing(height: 1000)
        ..strokes.addAll([
          line(1, const Offset(110, 110), const Offset(190, 190)),
          line(2, const Offset(150, 150), const Offset(450, 150)), // a third inside
          line(3, const Offset(600, 600), const Offset(700, 700)),
        ]);
      const loop = [Offset(100, 100), Offset(250, 100), Offset(250, 250), Offset(100, 250)];
      expect(d.inside(loop).map((s) => s.id), [1]);
    });

    test('a move or resize keeps the stroke and its place', () {
      final s = line(4, const Offset(100, 100), const Offset(200, 100));
      final moved = s.copy(scale: 2, shift: const Offset(-100, 0));
      expect(moved.id, 4);
      expect(moved.size, 12);
      expect(moved.points.first.x, 100);
      expect(moved.points.last.x, 300);
    });

    test('undo and redo across every kind of change', () {
      final d = Drawing(height: 1000);
      expect(d.paper, Paper.dots);
      final h = History();
      final a = line(1, Offset.zero, const Offset(10, 10)), b = line(2, Offset.zero, const Offset(20, 20));
      h.record(d, Added([a]));
      h.record(d, Added([b]));
      h.record(d, Removed([a], d));
      expect(d.strokes.map((s) => s.id), [2]);
      h.record(d, Replaced([b], [b.copy(shift: const Offset(5, 5))]));
      h.record(d, const PaperChanged(Paper.dots, Paper.grid));
      expect(d.paper, Paper.grid);

      expect(h.undo(d), isTrue); // paper
      expect(d.paper, Paper.dots);
      expect(h.undo(d), isTrue); // move
      expect(d.strokes.single.points.last.x, 20);
      expect(h.undo(d), isTrue); // erase: back in its old place, under b
      expect(d.strokes.map((s) => s.id), [1, 2]);
      expect(h.redo(d), isTrue);
      expect(d.strokes.map((s) => s.id), [2]);
      h.record(d, Removed(List.of(d.strokes), d)); // clear the page
      expect(d.strokes, isEmpty);
      expect(h.canRedo, isFalse, reason: 'a new change ends the redo trail');
      h.undo(d);
      expect(d.strokes.map((s) => s.id), [2]);
    });
  });

  group('file', () {
    test('strokes ride along in a PNG that still decodes', () async {
      final png = await plainPng(40, 30);
      final d = Drawing(height: 750)..strokes.add(line(1, const Offset(1, 2), const Offset(3, 4)));
      final photo = Uint8List.fromList(List.generate(300, (i) => i % 256));
      final packed = packDrawing(png, d, photo: photo);

      final opened = unpackDrawing(packed);
      expect(opened.drawing?.strokes.single.points.last.x, 3);
      expect(opened.drawing?.height, 750);
      expect(opened.photo, photo);

      // the chunks are well formed: a PNG decoder reads the picture
      final codec = await ui.instantiateImageCodec(packed);
      final frame = await codec.getNextFrame();
      expect(frame.image.width, 40);
      frame.image.dispose();

      // packing again replaces, never doubles
      final again = packDrawing(packed, Drawing(height: 10));
      expect(unpackDrawing(again).drawing?.strokes, isEmpty);
      expect(unpackDrawing(again).photo, isNull);
      expect(again.length, lessThan(packed.length));
    });

    test('a picture with no strokes is itself the thing to draw over', () async {
      final png = await plainPng(8, 8);
      final opened = unpackDrawing(png);
      expect(opened.drawing, isNull);
      expect(opened.photo, png);
      final jpegish = Uint8List.fromList([0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3]);
      expect(unpackDrawing(jpegish).photo, jpegish);
    });

    test('a drawing renders at twice its units, its strokes inside', () async {
      final d = Drawing(height: 500)..strokes.add(line(1, const Offset(100, 100), const Offset(900, 400)));
      final png = await exportDrawing(d);
      final codec = await ui.instantiateImageCodec(png);
      final frame = await codec.getNextFrame();
      expect([frame.image.width, frame.image.height], [2000, 1000]);
      frame.image.dispose();
      expect(unpackDrawing(png).drawing?.strokes, hasLength(1));
    });

    test('decodePicture preserves small images and scales down oversized ones', () async {
      final small = await plainPng(120, 80);
      final decodedSmall = await decodePicture(small, maxSide: 200);
      expect([decodedSmall.width, decodedSmall.height], [120, 80]);
      decodedSmall.dispose();

      final large = await plainPng(400, 200);
      final decodedLarge = await decodePicture(large, maxSide: 100);
      expect([decodedLarge.width, decodedLarge.height], [100, 50]);
      decodedLarge.dispose();
    });
  });

  group('editor', () {
    /// A page with a button that opens the editor and keeps what it gives.
    Future<List<NewFile?>> host(WidgetTester tester, {Future<Uint8List> Function()? source}) async {
      final results = <NewFile?>[];
      tester.view.physicalSize = const Size(800, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => Scaffold(
              body: Center(
                child: TextButton(
                  onPressed: () async => results.add(await openDrawing(context, source: source)),
                  child: const Text('open'),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      // a picture still loading spins, so no settling
      for (var i = 0; i < 30; i++) {
        await tester.pump(const Duration(milliseconds: 20));
      }
      return results;
    }

    DrawingEditorState editor(WidgetTester tester) => tester.state(find.byType(DrawingEditor));

    Future<void> done(WidgetTester tester) async {
      await tester.tap(find.byTooltip('Done'));
      await tester.pump();
      // rendering the PNG is real work off the fake clock
      await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 300)));
      await tester.pumpAndSettle();
    }

    testWidgets('a stroke drawn and saved comes back as a PNG with its strokes', (tester) async {
      final results = await host(tester);
      await tester.timedDrag(find.byKey(pageKey), const Offset(300, 200), const Duration(milliseconds: 300));
      await tester.pump();
      expect(editor(tester).drawing!.strokes, hasLength(1));
      await done(tester);

      final saved = results.single!;
      expect(saved.name, startsWith('Drawing, '));
      expect(saved.name, endsWith('.png'));
      final opened = unpackDrawing(saved.bytes!);
      expect(opened.drawing!.strokes.single.brush, Brush.pen);

      // opened again, the stroke is there to change
      final again = await host(tester, source: () async => saved.bytes!);
      expect(editor(tester).drawing!.strokes, hasLength(1));
      await tester.tap(find.byTooltip('Eraser'));
      await tester.pump();
      final s = editor(tester).drawing!.strokes.single;
      // erase along the stroke's middle, in screen terms
      final st = editor(tester);
      final mid = s.points[s.points.length ~/ 2];
      final page = tester.getTopLeft(find.byKey(pageKey));
      final at = page + st.toScreen(Offset(mid.x, mid.y));
      await tester.dragFrom(at - const Offset(10, 10), const Offset(20, 20));
      await tester.pump();
      expect(editor(tester).drawing!.strokes, isEmpty);
      await done(tester);
      expect(again, [null], reason: 'an emptied drawing saves nothing new');
    });

    testWidgets('closing with nothing drawn saves nothing', (tester) async {
      final results = await host(tester);
      await done(tester);
      expect(results, [null]);
    });

    testWidgets('the lasso picks strokes to delete, and undo brings them back', (tester) async {
      await host(tester);
      final canvas = find.byKey(pageKey);
      final origin = tester.getTopLeft(canvas);
      await tester.timedDragFrom(
        origin + const Offset(100, 100),
        const Offset(150, 0),
        const Duration(milliseconds: 200),
      );
      await tester.timedDragFrom(
        origin + const Offset(100, 500),
        const Offset(150, 0),
        const Duration(milliseconds: 200),
      );
      await tester.pump();
      expect(editor(tester).drawing!.strokes, hasLength(2));

      await tester.tap(find.byTooltip('Select'));
      await tester.pump();
      // a loop around the first stroke only
      final g = await tester.startGesture(origin + const Offset(60, 60));
      for (final p in const [Offset(320, 60), Offset(320, 160), Offset(60, 160), Offset(60, 65)]) {
        await g.moveTo(origin + p);
        await tester.pump(const Duration(milliseconds: 16));
      }
      await g.up();
      await tester.pumpAndSettle();
      expect(find.text('1 selected'), findsOneWidget);

      await tester.tap(find.byTooltip('Delete'));
      await tester.pumpAndSettle();
      expect(editor(tester).drawing!.strokes, hasLength(1));
      await tester.tap(find.byTooltip('Undo'));
      await tester.pump();
      expect(editor(tester).drawing!.strokes, hasLength(2));
    });

    testWidgets('a plain picture opens as the page to draw over, centered without resizing', (tester) async {
      late Uint8List png;
      await tester.runAsync(() async => png = await plainPng(300, 150));
      await host(tester, source: () async => png);
      await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 200)));
      await tester.pump();
      final st = editor(tester);
      final d = st.drawing!;
      expect(d.isEmpty, isTrue);
      expect(d.height, closeTo(500, 0.01), reason: "the photo's shape");
      expect(find.text('Mark up'), findsOneWidget);
      // 800x1000 viewport, asymmetric chrome padding (top 68, bottom 92) -> centered at (400, 488)
      final center = st.toScreen(Offset(d.width / 2, d.height / 2));
      expect(center.dx, closeTo(400, 0.5));
      expect(center.dy, closeTo(488, 0.5));
      expect(st.toScreen(Offset.zero).dy, greaterThanOrEqualTo(68));
      expect(st.toScreen(Offset(d.width, d.height)).dy, lessThanOrEqualTo(1000 - 92));
    });

    testWidgets('widescreen desktop fills edge-to-edge with dot grid and adapts ink to dark surface', (tester) async {
      final results = <NewFile?>[];
      tester.view.physicalSize = const Size(1920, 800);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final darkTheme = ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF4F7CAC), brightness: Brightness.dark),
      );
      await tester.pumpWidget(
        MaterialApp(
          theme: darkTheme,
          home: Builder(
            builder: (context) => Scaffold(
              body: TextButton(
                onPressed: () async => results.add(await openDrawing(context)),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      for (var i = 0; i < 20; i++) {
        await tester.pump(const Duration(milliseconds: 20));
      }

      final st = editor(tester);
      final d = st.drawing!;
      expect(d.paper, Paper.dots);
      // 1920x800 viewport -> height matches exact 800/1920 aspect ratio and fills edge-to-edge
      expect(d.height, closeTo(800 * pageWidth / 1920, 0.01));
      expect(st.toScreen(Offset.zero), Offset.zero);
      expect(st.toScreen(Offset(d.width, d.height)).dx, closeTo(1920, 0.5));
      expect(st.toScreen(Offset(d.width, d.height)).dy, closeTo(800, 0.5));

      // Draw a stroke in dark mode and verify it stores semantic autoInk (0)
      // so it adapts automatically across light, dark, and colored surfaces.
      await tester.timedDrag(find.byKey(pageKey), const Offset(200, 100), const Duration(milliseconds: 200));
      await tester.pump();
      expect(d.strokes, hasLength(1));
      expect(d.strokes.single.color, autoInk);
      expect(resolveInk(d.strokes.single.color, darkTheme.colorScheme.onSurface), darkTheme.colorScheme.onSurface);

      // Tapping the color/size button toggles the inline floating brush tray;
      // tapping the canvas dismisses it without drawing a stray dot.
      await tester.tap(find.byTooltip('Color and size'));
      await tester.pumpAndSettle();
      expect(find.byTooltip('Hide brush options'), findsOneWidget);
      await tester.tapAt(const Offset(200, 200));
      await tester.pumpAndSettle();
      expect(find.byTooltip('Color and size'), findsOneWidget);
      expect(d.strokes, hasLength(1), reason: 'dismissing tray should not add a dot');

      await done(tester);
      final saved = unpackDrawing(results.single!.bytes!);
      expect(saved.drawing!.paper, Paper.dots);
      expect(saved.drawing!.strokes.single.color, autoInk);
    });

    testWidgets('reopened surface drawing fills widescreen desktop immediately without resizing', (tester) async {
      late Uint8List savedPng;
      await tester.runAsync(() async {
        final d = Drawing(height: 800 * pageWidth / 1920)
          ..strokes.add(line(1, const Offset(100, 100), const Offset(500, 200)));
        savedPng = await exportDrawing(d);
      });

      tester.view.physicalSize = const Size(1920, 800);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => Scaffold(
              body: TextButton(
                onPressed: () => openDrawing(context, source: () async => savedPng),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 200)));
      await tester.pumpAndSettle();

      final st = editor(tester);
      final d = st.drawing!;
      expect(st.toScreen(Offset.zero), Offset.zero);
      expect(st.toScreen(Offset(d.width, d.height)).dx, closeTo(1920, 0.5));
      expect(st.toScreen(Offset(d.width, d.height)).dy, closeTo(800, 0.5));
    });

    testWidgets('DrawingCanvas sizes to aspect ratio and caps at card maxHeight', (tester) async {
      final wide = Drawing(height: 500)..strokes.add(line(1, const Offset(50, 50), const Offset(900, 400)));
      final tall = Drawing(height: 2000)..strokes.add(line(1, const Offset(50, 50), const Offset(500, 1800)));

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Column(
              children: [
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 300, maxHeight: 240),
                  child: DrawingCanvas(key: const ValueKey('wide'), drawing: wide, ink: Colors.white),
                ),
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 300, maxHeight: 240),
                  child: DrawingCanvas(key: const ValueKey('tall'), drawing: tall, ink: Colors.black),
                ),
              ],
            ),
          ),
        ),
      );

      expect(tester.getSize(find.byKey(const ValueKey('wide'))), const Size(300, 150));
      expect(tester.getSize(find.byKey(const ValueKey('tall'))), const Size(300, 240));
    });

    testWidgets('compact 360dp phone drawing toolbar renders without overflow', (tester) async {
      tester.view.physicalSize = const Size(360, 740);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => Scaffold(
              body: TextButton(onPressed: () => openDrawing(context), child: const Text('open')),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
    });
  });
}
