import 'dart:async';
import 'dart:convert';

import 'package:chit/core/hlc.dart';
import 'package:chit/core/protocol.dart';
import 'package:chit/data/api.dart';
import 'package:chit/data/database.dart';
import 'package:chit/data/replica.dart';
import 'package:chit/data/sync.dart';
import 'package:chit/state/providers.dart';
import 'package:chit/ui/labels_ui.dart';
import 'package:chit/ui/note_card.dart';
import 'package:chit/ui/settings.dart';
import 'package:chit/ui/theme.dart';
import 'package:drift/drift.dart' show driftRuntimeOptions;
import 'package:drift/native.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:material_ui/material_ui.dart';

const _me = 'useruseruser001';

void main() {
  driftRuntimeOptions.dontWarnAboutMultipleDatabases = true;

  Future<Replica> fresh() async {
    final r = Replica(ChitDb(NativeDatabase.memory()));
    await r.setMeta('user', _me);
    await r.setMeta('cursor', '1');
    return r;
  }

  group('LabelSuggestion & SuggestionsState', () {
    test('parses existing label, new name, others, and resolves deleted labels safely', () {
      final state = SuggestionsState.fromJson({
        'available': true,
        'enabled': true,
        'suggestions': [
          {
            'id': 'sug000000000001',
            'note': 'note00000000001',
            'label': 'lbl000000000001',
            'probability': 0.91,
            'others': [
              {'label': 'lbl000000000002', 'probability': 0.44},
              {'label': 'lbl000000000003', 'probability': 0.31},
            ],
            'status': 'pending',
            'created': '2026-12-05T10:00:00Z',
          },
          {
            'id': 'sug000000000002',
            'note': 'note00000000002',
            'name': 'Travel',
            'probability': 0,
            'others': <Object?>[],
            'status': 'pending',
            'created': '2026-12-05T10:01:00Z',
          },
        ],
      });

      expect(state.available, isTrue);
      expect(state.enabled, isTrue);
      expect(state.byNote, hasLength(2));

      final labels = [
        Label({'id': 'lbl000000000001', 'name': 'Recipes'}),
        Label({'id': 'lbl000000000002', 'name': 'Home'}),
        Label({'id': 'lbl000000000003', 'name': 'Car'}),
      ];

      final s1 = state.byNote['note00000000001']!;
      expect(s1.isNew, isFalse);
      expect(s1.resolveName(labels), 'Recipes');
      expect(s1.otherLabelIds, ['lbl000000000002', 'lbl000000000003']);
      // Deleted or unknown label id resolves to null so the UI hides it.
      expect(s1.resolveName([Label({'id': 'lbl000000000001', 'name': 'Recipes', 'deleted': true})]), isNull);

      final s2 = state.byNote['note00000000002']!;
      expect(s2.isNew, isTrue);
      expect(s2.isNewFor(labels), isTrue);
      expect(s2.resolveName(labels), 'Travel');
      // Once a "Travel" label exists (e.g. accepted on another note), isNewFor flips false.
      expect(s2.isNewFor([...labels, Label({'id': 'lbl4', 'name': 'travel'})]), isFalse);
    });

    test('hides suggestions when unavailable or disabled', () {
      final unavailable = SuggestionsState.fromJson({
        'available': false,
        'enabled': true,
        'suggestions': [
          {'id': 's1', 'note': 'n1', 'name': 'Travel', 'status': 'pending'},
        ],
      });
      expect(unavailable.available, isFalse);
      expect(unavailable.byNote, isEmpty);

      final disabled = SuggestionsState.fromJson({
        'available': true,
        'enabled': false,
        'suggestions': [
          {'id': 's1', 'note': 'n1', 'name': 'Travel', 'status': 'pending'},
        ],
      });
      expect(disabled.available, isTrue);
      expect(disabled.enabled, isFalse);
      expect(disabled.byNote, isEmpty);
    });
  });

  group('SyncEngine suggestions integration', () {
    test('loads pending suggestions on stream open, merges SSE suggestion, answers, and toggles settings', () async {
      final replica = await fresh();
      final body = StreamController<List<int>>();
      final posted = <({String path, Map<String, Object?> body})>[];

      final api = ChitApi(
        server: 'https://chit.example',
        token: 'x',
        client: MockClient.streaming((req, stream) async {
          if (req.url.path.endsWith('/stream')) {
            return http.StreamedResponse(body.stream, 200);
          }
          if (req.method == 'GET' && req.url.path == '/api/chit/suggestions') {
            return http.StreamedResponse(
              Stream.value(
                utf8.encode(
                  jsonEncode({
                    'available': true,
                    'enabled': true,
                    'suggestions': [
                      {
                        'id': 'sug000000000001',
                        'note': 'note00000000001',
                        'label': 'lbl000000000001',
                        'probability': 0.88,
                        'others': <Object?>[],
                        'status': 'pending',
                      },
                    ],
                  }),
                ),
              ),
              200,
            );
          }
          final raw = await stream.bytesToString();
          if (req.method == 'POST' && req.url.path.startsWith('/api/chit/suggestions')) {
            posted.add((path: req.url.path, body: (jsonDecode(raw) as Map).cast<String, Object?>()));
            return http.StreamedResponse(const Stream.empty(), 204);
          }
          return http.StreamedResponse(Stream.value(utf8.encode('{"results":[]}')), 200);
        }),
      );

      final engine = SyncEngine(replica: replica, api: api, me: _me, clock: HlcClock('dev00001'));
      await engine.start();
      await pumpEventQueue(times: 50);

      expect(engine.suggestions.available, isTrue);
      expect(engine.suggestions.enabled, isTrue);
      expect(engine.suggestions.byNote.keys, ['note00000000001']);

      // Live SSE suggestion arrives without a seq id.
      body.add(
        utf8.encode(
          'event: suggestion\ndata: ${jsonEncode({
            'id': 'sug000000000002',
            'note': 'note00000000002',
            'name': 'Travel',
            'probability': 0.0,
            'others': <Object?>[],
            'status': 'pending',
          })}\n\n',
        ),
      );
      await pumpEventQueue(times: 50);

      expect(engine.suggestions.byNote.keys, unorderedEquals(['note00000000001', 'note00000000002']));
      expect(engine.suggestions.byNote['note00000000002']?.name, 'Travel');

      // Answering removes it locally and posts to the server.
      await engine.answerSuggestion(
        engine.suggestions.byNote['note00000000001']!,
        status: 'accepted',
        label: 'lbl000000000001',
      );
      expect(engine.suggestions.byNote.containsKey('note00000000001'), isFalse);
      expect(posted.last.path, '/api/chit/suggestions/sug000000000001');
      expect(posted.last.body, {'status': 'accepted', 'label': 'lbl000000000001'});

      // Disabling clears pending suggestions and posts settings.
      await engine.setSuggestionsEnabled(false);
      expect(engine.suggestions.enabled, isFalse);
      expect(engine.suggestions.byNote, isEmpty);
      expect(posted.last.path, '/api/chit/suggestions/settings');
      expect(posted.last.body, {'enabled': false});

      await body.close();
      await engine.stop();
    });
  });

  group('Suggestion UI widgets', () {
    testWidgets('LabelSuggestionBar shows existing and new label prompts and fires actions', (tester) async {
      var accepted = 0, other = 0, dismissed = 0;

      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(null, Brightness.light),
          home: Scaffold(
            body: Column(
              children: [
                SizedBox(
                  width: 170,
                  child: LabelSuggestionBar(
                    labelName: 'Recipes',
                    isNew: false,
                    compact: true,
                    onAccept: () => accepted++,
                    onOther: () => other++,
                    onDismiss: () => dismissed++,
                  ),
                ),
                LabelSuggestionBar(
                  labelName: 'Travel',
                  isNew: true,
                  compact: false,
                  onAccept: () => accepted++,
                  onOther: () => other++,
                  onDismiss: () => dismissed++,
                ),
              ],
            ),
          ),
        ),
      );

      expect(find.text('Label as Recipes?'), findsOneWidget);
      expect(find.text('New label "Travel"?'), findsOneWidget);

      // Expressive pill buttons meet compact 32dp minimum hit targets.
      expect(tester.getSize(find.byTooltip('Label as Recipes')).height, greaterThanOrEqualTo(32));
      expect(tester.getSize(find.byTooltip('Dismiss suggestion').first).height, greaterThanOrEqualTo(32));

      await tester.tap(find.byTooltip('Label as Recipes'));
      await tester.tap(find.text('Other…').first);
      await tester.tap(find.byTooltip('Dismiss suggestion').first);
      await tester.pump();

      expect(accepted, 1);
      expect(other, 1);
      expect(dismissed, 1);
    });

    testWidgets('showLabelPicker lists suggested labels first and reports picked label', (tester) async {
      final lib = Library(
        notes: [Note({'id': 'note00000000001', 'owner': _me, 'title': 'Pasta'})],
        items: const {},
        members: const {},
        states: const {},
        labels: [
          Label({'id': 'l1', 'name': 'Car'}),
          Label({'id': 'l2', 'name': 'Home'}),
          Label({'id': 'l3', 'name': 'Recipes'}),
        ],
        attachments: const {},
      );
      String? picked;

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            engineProvider.overrideWithValue(null),
            libraryProvider.overrideWith((_) => Stream.value(lib)),
          ],
          child: MaterialApp(
            theme: buildTheme(null, Brightness.light),
            home: Builder(
              builder: (context) => Scaffold(
                body: Center(
                  child: FilledButton(
                    onPressed: () => showLabelPicker(
                      context,
                      const ['note00000000001'],
                      suggested: const ['l3', 'l2'],
                      onPicked: (id) => picked = id,
                    ),
                    child: const Text('Open'),
                  ),
                ),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      expect(find.text('Suggested'), findsOneWidget);
      expect(find.text('All labels'), findsOneWidget);
      // Suggested labels appear in Jev's order above the remaining labels.
      final recipesY = tester.getTopLeft(find.text('Recipes')).dy;
      final homeY = tester.getTopLeft(find.text('Home')).dy;
      final carY = tester.getTopLeft(find.text('Car')).dy;
      expect(recipesY, lessThan(homeY));
      expect(homeY, lessThan(carY));

      await tester.tap(find.text('Home'));
      await tester.pump();
      expect(picked, 'l2');
    });

    testWidgets('Settings hides Label suggestions toggle when server reports unavailable', (tester) async {
      final db = ChitDb(NativeDatabase.memory());
      addTearDown(db.close);
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            dbProvider.overrideWithValue(db),
            engineProvider.overrideWithValue(null),
            suggestionsProvider.overrideWith((_) => Stream.value(SuggestionsState.unavailable)),
          ],
          child: MaterialApp(
            theme: buildTheme(null, Brightness.light),
            home: Builder(
              builder: (context) => Scaffold(
                body: Center(
                  child: FilledButton(onPressed: () => showSettings(context), child: const Text('Settings')),
                ),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Settings'));
      await tester.pumpAndSettle();
      expect(find.text('Labels'), findsOneWidget);
      expect(find.text('Label suggestions'), findsNothing);
    });

    testWidgets('Settings shows Label suggestions toggle when server reports available', (tester) async {
      final db = ChitDb(NativeDatabase.memory());
      addTearDown(db.close);
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            dbProvider.overrideWithValue(db),
            engineProvider.overrideWithValue(null),
            suggestionsProvider.overrideWith(
              (_) => Stream.value(const SuggestionsState(available: true, enabled: true, byNote: {})),
            ),
          ],
          child: MaterialApp(
            theme: buildTheme(null, Brightness.light),
            home: Builder(
              builder: (context) => Scaffold(
                body: Center(
                  child: FilledButton(onPressed: () => showSettings(context), child: const Text('Settings')),
                ),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Settings'));
      await tester.pumpAndSettle();
      final finder = find.widgetWithText(SwitchListTile, 'Label suggestions');
      expect(finder, findsOneWidget);
      final tile = tester.widget<SwitchListTile>(finder);
      expect(tile.value, isTrue);

      // Labels and Label suggestions sit in distinct semantics containers.
      final semantics = tester.ensureSemantics();
      final labelsNode = tester.getSemantics(find.text('Labels'));
      final toggleNode = tester.getSemantics(find.text('Label suggestions'));
      expect(toggleNode.parent, isNot(equals(labelsNode)));
      expect(labelsNode, isNot(equals(toggleNode)));
      semantics.dispose();
    });

    testWidgets('NoteCard shows inline suggestion when unlabeled and hides it during selection', (tester) async {
      final note = Note({'id': 'note00000000001', 'owner': _me, 'title': 'Pasta carbonara', 'body': 'Eggs and cheese'});
      const sug = LabelSuggestion(id: 'sug1', note: 'note00000000001', label: 'lbl1');
      var accepted = 0;

      await tester.pumpWidget(
        ProviderScope(
          overrides: [engineProvider.overrideWithValue(null)],
          child: MaterialApp(
            theme: buildTheme(null, Brightness.light),
            home: Scaffold(
              body: SizedBox(
                width: 200,
                child: NoteCard(
                  view: NoteView(
                    note: note,
                    items: const [],
                    members: const [],
                    state: null,
                    labels: const [],
                    attachments: const [],
                  ),
                  me: _me,
                  suggestion: (suggestion: sug, labelName: 'Recipes', isNew: false),
                  onAcceptSuggestion: () => accepted++,
                ),
              ),
            ),
          ),
        ),
      );

      expect(find.text('Label as Recipes?'), findsOneWidget);
      await tester.tap(find.byTooltip('Label as Recipes'));
      await tester.pump();
      expect(accepted, 1);

      // Re-render in selecting mode: suggestion strip folds away.
      await tester.pumpWidget(
        ProviderScope(
          overrides: [engineProvider.overrideWithValue(null)],
          child: MaterialApp(
            theme: buildTheme(null, Brightness.light),
            home: Scaffold(
              body: SizedBox(
                width: 200,
                child: NoteCard(
                  view: NoteView(
                    note: note,
                    items: const [],
                    members: const [],
                    state: null,
                    labels: const [],
                    attachments: const [],
                  ),
                  me: _me,
                  selecting: true,
                  suggestion: (suggestion: sug, labelName: 'Recipes', isNew: false),
                  onAcceptSuggestion: () => accepted++,
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Label as Recipes?'), findsNothing);
    });
  });
}
