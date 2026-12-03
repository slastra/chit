import 'dart:async';
import 'dart:convert';

import 'package:chit/core/protocol.dart';
import 'package:chit/data/api.dart';
import 'package:chit/data/previews.dart';
import 'package:chit/state/providers.dart';
import 'package:chit/ui/link_preview.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:material_ui/material_ui.dart';

final _article = {
  'url': 'https://example.com/story',
  'kind': 'page',
  'title': 'A story',
  'description': 'What happened',
  'site': 'The Paper',
  'image': '/api/files/link_previews/abc/preview_x.png',
  'imageWidth': 1200,
  'imageHeight': 630,
};

/// A server that answers previews from [pages] (404 for any other link),
/// or fails while [down], counting the requests.
final class _Server {
  _Server(this.pages);
  final Map<String, Map<String, Object?>> pages;
  var asked = 0;
  var down = false;
  Completer<void>? hold;

  ChitApi get api => ChitApi(
    server: 'https://chit.test',
    token: 't',
    client: MockClient((req) async {
      asked++;
      await hold?.future;
      if (down) return http.Response('{"message":"bad gateway"}', 502);
      expect(req.url.path, '/api/chit/preview');
      final page = pages[req.url.queryParameters['url']];
      return page == null
          ? http.Response('{"message":"that link has no preview"}', 404)
          : http.Response(jsonEncode(page), 200);
    }),
  );
}

void main() {
  test('a preview reads its fields', () {
    final p = LinkPreview(_article);
    expect(p.title, 'A story');
    expect(p.isVideo, isFalse);
    expect(p.hasImage, isTrue);
    expect(p.aspect, closeTo(1.905, 0.001));
    expect(LinkPreview({'kind': 'video'}).isVideo, isTrue);
    expect(LinkPreview({}).aspect, isNull);
  });

  test('a link is asked for once, without its fragment', () async {
    final server = _Server({'https://example.com/story': _article})..hold = Completer();
    final previews = Previews(server.api);
    final link = Uri.parse('https://example.com/story#comments');
    final a = previews.get(link), b = previews.get(Uri.parse('https://example.com/story'));
    server.hold!.complete();
    expect((await a)?.title, 'A story');
    expect((await b)?.title, 'A story');
    expect(previews.peek(link)?.site, 'The Paper');
    await previews.get(link);
    expect(server.asked, 1);
  });

  test('a page with none is remembered as none', () async {
    final server = _Server({});
    final previews = Previews(server.api);
    final link = Uri.parse('https://example.com/bare');
    expect(await previews.get(link), isNull);
    expect(previews.known(link), isTrue);
    expect(await previews.get(link), isNull);
    expect(server.asked, 1);
  });

  test('an unreachable server is asked again a minute later', () async {
    final server = _Server({'https://example.com/story': _article})..down = true;
    var now = DateTime(2026, 12, 3, 12);
    final previews = Previews(server.api, now: () => now);
    final link = Uri.parse('https://example.com/story');
    expect(await previews.get(link), isNull);
    expect(previews.known(link), isFalse);
    expect(await previews.get(link), isNull);
    expect(server.asked, 1, reason: 'not asked again within the minute');
    server.down = false;
    now = now.add(const Duration(minutes: 2));
    expect((await previews.get(link))?.title, 'A story');
    expect(server.asked, 2);
  });

  test("a preview's picture is a public path with a thumbnail", () {
    final api = ChitApi(server: 'https://chit.test');
    expect(
      api.previewImageUrl(LinkPreview(_article), thumb: '640x0').toString(),
      'https://chit.test/api/files/link_previews/abc/preview_x.png?thumb=640x0',
    );
  });

  Widget card(LinkPreview p, {bool compact = false}) => ProviderScope(
    overrides: [previewsProvider.overrideWithValue(null)],
    child: MaterialApp(
      home: Scaffold(
        body: SizedBox(
          width: 320,
          child: LinkPreviewCard(
            link: Uri.parse('https://example.com/story'),
            preview: p,
            ink: Colors.black,
            compact: compact,
          ),
        ),
      ),
    ),
  );

  testWidgets('the card shows the page, a video with a play mark', (tester) async {
    await tester.pumpWidget(card(LinkPreview(_article)));
    expect(find.text('A story'), findsOneWidget);
    expect(find.text('The Paper'), findsOneWidget);
    expect(find.text('What happened'), findsOneWidget);
    expect(find.byIcon(Icons.play_arrow_rounded), findsNothing);
    // the picture leads, drawn at Open Graph's shape
    final picture = tester.getSize(find.byType(PreviewPicture));
    expect(picture.width / picture.height, closeTo(1.91, 0.01));

    await tester.pumpWidget(card(LinkPreview({..._article, 'kind': 'video', 'site': 'YouTube'})));
    expect(find.byIcon(Icons.play_arrow_rounded), findsOneWidget);
  });

  testWidgets('the compact card is a row, without the description', (tester) async {
    await tester.pumpWidget(card(LinkPreview(_article), compact: true));
    expect(find.text('A story'), findsOneWidget);
    expect(find.text('What happened'), findsNothing);
    final picture = tester.getSize(find.byType(PreviewPicture));
    expect(picture.width, 72);
    expect(picture.height, greaterThanOrEqualTo(72));
  });
}
