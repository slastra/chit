import 'package:chit/ui/create.dart';
import 'package:chit/ui/expressive.dart';
import 'package:chit/ui/theme.dart';
import 'package:chit/ui/theme_spec.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  test('ThemeSpec derives surfaceBright and surfaceDim on its neutral ladder', () {
    const darkSpec = ThemeSpec(
      brightness: Brightness.dark,
      accent: Color(0xFFBEBEDA),
      background: Color(0xFF000000),
      foreground: Color(0xFFCDCDCD),
    );
    final dark = darkSpec.scheme(seed);
    expect(dark.surfaceDim, const Color(0xFF000000));
    expect(dark.surfaceBright, Color.lerp(const Color(0xFF000000), const Color(0xFFCDCDCD), 0.24));

    const lightSpec = ThemeSpec(
      brightness: Brightness.light,
      accent: Color(0xFF4F7CAC),
      background: Color(0xFFFFFFFF),
      foreground: Color(0xFF111111),
    );
    final light = lightSpec.scheme(seed);
    expect(light.surfaceBright, const Color(0xFFFFFFFF));
    expect(light.surfaceDim, Color.lerp(const Color(0xFFFFFFFF), const Color(0xFF111111), 0.13));
  });

  test('EmphasizedText increases font weight across M3 roles', () {
    final theme = buildTheme(null, Brightness.light);
    final text = ThemeData.localize(theme, theme.typography.englishLike).textTheme;
    expect(text.headlineSmallEmphasized?.fontWeight, FontWeight.w500);
    expect(text.titleLargeEmphasized?.fontWeight, FontWeight.w500);
    expect(text.titleMediumEmphasized?.fontWeight, FontWeight.w600);
    expect(text.labelLargeEmphasized?.fontWeight, FontWeight.w600);
  });

  testWidgets('SegmentedList separates cleanly in light mode and morphs selected rows', (tester) async {
    final theme = buildTheme(null, Brightness.light);
    await tester.pumpWidget(
      MaterialApp(
        theme: theme,
        home: Scaffold(
          backgroundColor: theme.colorScheme.surfaceContainer,
          body: const SegmentedList(
            selected: {1},
            children: [
              ListTile(title: Text('First')),
              ListTile(title: Text('Second')),
            ],
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    final materials = tester
        .widgetList<Material>(find.descendant(of: find.byType(SegmentedList), matching: find.byType(Material)))
        .toList();
    expect(materials.first.color, theme.colorScheme.surfaceContainerLowest);
    expect(materials.last.color, theme.colorScheme.secondaryContainer);
    final selectedShape = materials.last.shape as RoundedRectangleBorder;
    expect(selectedShape.borderRadius, const BorderRadius.vertical(top: Radius.circular(12), bottom: Radius.circular(12)));
  });

  testWidgets('ConnectedButtonGroup updates selection and morphs selected segment to pill', (tester) async {
    var picked = 'a';
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(null, Brightness.light),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) => ConnectedButtonGroup<String>(
              values: const ['a', 'b', 'c'],
              selected: picked,
              label: (v) => v.toUpperCase(),
              onSelected: (v) => setState(() => picked = v),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('B'));
    await tester.pumpAndSettle();
    expect(picked, 'b');
  });

  testWidgets('LoadingIndicator renders both spring-morphing and progress modes', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(null, Brightness.dark),
        home: const Scaffold(
          body: Column(
            children: [
              LoadingIndicator(contained: true),
              LoadingIndicator(contained: true, progress: 0.5),
            ],
          ),
        ),
      ),
    );
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.byType(LoadingIndicator), findsNWidgets(2));
  });

  testWidgets('FloatingToolbar vibrant preserves selected and disabled icon button states', (tester) async {
    final theme = buildTheme(null, Brightness.light);
    await tester.pumpWidget(
      MaterialApp(
        theme: theme,
        home: Scaffold(
          body: FloatingToolbar(
            vibrant: true,
            children: [
              IconButton(isSelected: true, icon: const Icon(Icons.push_pin), onPressed: () {}),
              const IconButton(icon: Icon(Icons.archive_outlined), onPressed: null),
            ],
          ),
        ),
      ),
    );
    final iconTheme = tester.widget<IconButtonTheme>(find.byType(IconButtonTheme));
    final style = iconTheme.data.style!;
    expect(style.backgroundColor?.resolve({WidgetState.selected}), theme.colorScheme.primary);
    expect(style.foregroundColor?.resolve({WidgetState.selected}), theme.colorScheme.onPrimary);
    expect(
      style.foregroundColor?.resolve({WidgetState.disabled}),
      theme.colorScheme.onPrimaryContainer.withValues(alpha: 0.38),
    );
  });

  testWidgets('NewNoteFabMenu opens cleanly on short landscape viewports without overflow', (tester) async {
    tester.view.physicalSize = const Size(700, 360);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(null, Brightness.light),
        home: const Scaffold(floatingActionButton: NewNoteFabMenu()),
      ),
    );
    await tester.tap(find.byIcon(Icons.add));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(find.text('Note'), findsOneWidget);
    expect(find.text('Link'), findsOneWidget);
  });

  testWidgets('WavyProgress renders calmly with reduced motion enabled', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(null, Brightness.light),
        home: const MediaQuery(
          data: MediaQueryData(disableAnimations: true),
          child: Scaffold(body: Center(child: SizedBox(width: 200, child: WavyProgress(value: 0.5)))),
        ),
      ),
    );
    await tester.pump();
    expect(find.byType(WavyProgress), findsOneWidget);
  });
}
