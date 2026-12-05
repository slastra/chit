import 'package:chit/core/protocol.dart';
import 'package:chit/data/replica.dart';
import 'package:chit/ui/shelf.dart';
import 'package:flutter_test/flutter_test.dart';

const me = 'me0000000000001';

Library library() => Library(
  notes: [
    Note({'id': 'a', 'owner': me, 'title': 'Groceries', 'kind': 'list', 'created': '2026-11-01'}),
    Note({'id': 'b', 'owner': me, 'title': 'Trip', 'body': 'Hot Springs', 'created': '2026-11-02'}),
    Note({'id': 'c', 'owner': 'someone', 'title': 'Shared plan', 'created': '2026-11-03'}),
    Note({'id': 'd', 'owner': me, 'title': 'Old', 'created': '2026-11-04', 'trashed': '2026-11-05'}),
  ],
  items: {
    'a': [
      Item({'id': 'i1', 'note': 'a', 'text': 'milk'}),
    ],
  },
  members: const {},
  states: {
    'b': NoteState({'note': 'b', 'pinned': true, 'reminder': '2026-12-01T09:00:00Z'}),
    'c': NoteState({'note': 'c', 'reminder': '2026-11-10T09:00:00Z'}),
  },
  attachments: const {},
);

ShelfQuery q(Shelf shelf, {String query = '', Set<NoteFilter> filters = const {}, Set<String> found = const {}}) =>
    (shelf: shelf, label: null, query: query, filters: filters, me: me, found: found);

void main() {
  test('Notes: pinned first, the rest newest first, trash left out', () {
    final v = shelfView(library(), q(Shelf.notes));
    expect([for (final n in v.first) n.id], ['b']);
    expect([for (final n in v.second) n.id], ['c', 'a']);
    expect(v.firstLabel, 'Pinned');
  });

  test('search reaches items, chips narrow', () {
    expect([for (final n in shelfView(library(), q(Shelf.notes, query: 'MILK')).shown) n.id], ['a']);
    expect(
      [
        for (final n in shelfView(library(), q(Shelf.notes, filters: {NoteFilter.lists})).shown) n.id,
      ],
      ['a'],
    );
    expect(
      [
        for (final n in shelfView(library(), q(Shelf.notes, filters: {NoteFilter.shared})).shown) n.id,
      ],
      ['c'],
    );
  });

  test('every word must match, anywhere on the note', () {
    expect([for (final n in shelfView(library(), q(Shelf.notes, query: 'groceries milk')).shown) n.id], ['a']);
    expect(shelfView(library(), q(Shelf.notes, query: 'groceries springs')).shown, isEmpty);
  });

  test('what the server found is a hit too, on the shelf it belongs to', () {
    // "springs" is on b here; the server also found c (a photo's words,
    // say) and d, which is in the trash
    final found = {'c', 'd'};
    expect([for (final n in shelfView(library(), q(Shelf.notes, query: 'springs', found: found)).shown) n.id]..sort(), [
      'b',
      'c',
    ]);
    expect([for (final n in shelfView(library(), q(Shelf.trash, query: 'springs', found: found)).shown) n.id], ['d']);
    // with nothing typed, nothing is being searched for
    expect(shelfView(library(), q(Shelf.notes, found: found)).shown.length, 3);
    // the chips still hold
    expect(
      [
        for (final n in shelfView(
          library(),
          q(Shelf.notes, query: 'springs', found: found, filters: {NoteFilter.shared}),
        ).shown)
          n.id,
      ],
      ['c'],
    );
  });

  test('a search answer says what to tell the person', () {
    expect(SearchAnswer.fromJson({'results': [], 'mode': 'lexical', 'degraded': false}).notice, isNull);
    expect(SearchAnswer.unsupported().notice, isNull);
    expect(SearchAnswer.local('offline').notice, startsWith('Offline.'));
    expect(SearchAnswer.local('unreachable').notice, startsWith("Can't reach"));
    final degraded = SearchAnswer.fromJson({
      'results': [
        {
          'note_id': 'a',
          'matches': [
            {'source': 'ocr', 'snippet': 'Happy Paws'},
          ],
        },
      ],
      'mode': 'lexical',
      'degraded': true,
      'degraded_reason': 'embedding_timeout',
      'missing': ['semantic'],
    });
    expect(degraded.notice, 'Keyword search only right now.');
    expect(degraded.found, {'a'});
    expect(degraded.matches['a']!.single.source, 'ocr');
  });

  test('a search answer says why a note was found, when its card will not', () {
    final answer = SearchAnswer.fromJson({
      'results': [
        {
          'note_id': 'words',
          'matches': [
            {'source': 'title', 'snippet': 'Vet'},
            {'source': 'semantic'},
          ],
        },
        {
          'note_id': 'meaning',
          'matches': [
            {'source': 'semantic'},
          ],
        },
        {
          'note_id': 'photo',
          'matches': [
            {'source': 'semantic'},
            {'source': 'ocr', 'snippet': 'Happy Paws Clinic'},
          ],
        },
      ],
      'mode': 'hybrid',
    });
    expect(answer.why('words'), isNull);
    expect(answer.why('nothing'), isNull);
    expect(answer.why('meaning'), (label: 'Related', detail: ''));
    expect(answer.why('photo'), (label: 'In a picture', detail: 'Happy Paws Clinic'));
  });

  test('a search from Notes reaches the archive, under its own heading', () {
    final lib = Library(
      notes: [
        Note({'id': 'x', 'owner': me, 'title': 'Old receipts', 'created': '2026-10-01'}),
        Note({'id': 'y', 'owner': me, 'title': 'New receipts', 'created': '2026-11-01'}),
      ],
      items: const {},
      members: const {},
      states: {
        'x': NoteState({'note': 'x', 'archived': true}),
      },
      attachments: const {},
    );
    expect([for (final n in shelfView(lib, q(Shelf.notes)).shown) n.id], ['y']);
    final v = shelfView(lib, q(Shelf.notes, query: 'receipts'));
    expect([for (final n in v.first) n.id], ['y']);
    expect([for (final n in v.second) n.id], ['x']);
    expect((v.firstLabel, v.secondLabel), ('Notes', 'Archive'));
  });

  test('Reminders: upcoming soonest first, passed latest first', () {
    final v = shelfView(library(), q(Shelf.reminders), now: DateTime.utc(2026, 11, 20));
    expect([for (final n in v.first) n.id], ['b']);
    expect([for (final n in v.second) n.id], ['c']);
    expect((v.firstLabel, v.secondLabel), ('Upcoming', 'Earlier'));
  });

  test('Trash holds the trashed', () {
    expect([for (final n in shelfView(library(), q(Shelf.trash)).shown) n.id], ['d']);
  });

  test('the memo answers again without working it out again', () {
    final memo = ShelfMemo();
    final lib = library();
    final one = memo.of(lib, q(Shelf.notes, filters: {NoteFilter.lists}));
    expect(identical(memo.of(lib, q(Shelf.notes, filters: {NoteFilter.lists})), one), isTrue);
    expect(identical(memo.of(lib, q(Shelf.notes)), one), isFalse);
    expect(identical(memo.of(library(), q(Shelf.notes)), one), isFalse);
  });
}
