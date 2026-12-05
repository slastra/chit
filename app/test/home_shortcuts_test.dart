import 'package:chit/core/protocol.dart';
import 'package:chit/data/replica.dart';
import 'package:chit/ui/create.dart';
import 'package:chit/ui/home_shortcuts.dart';
import 'package:chit/ui/note_colors.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  final lib = Library(
    notes: [
      Note({'id': 'titled', 'title': ' Trip ', 'body': 'Hot Springs', 'color': 'teal'}),
      Note({'id': 'bodied', 'body': '\n  Call the plumber\nabout the sink'}),
      Note({'id': 'groceries', 'kind': 'list'}),
      Note({'id': 'sketch'}),
      Note({'id': 'blank'}),
    ],
    items: {
      'groceries': [
        Item({'id': 'i1', 'note': 'groceries', 'text': 'milk'}),
      ],
    },
    members: const {},
    states: const {},
    attachments: {
      'sketch': [
        Attachment({'id': 'a1', 'note': 'sketch', 'name': 'Drawing, Dec 4 10.00.png', 'type': 'image/png'}),
      ],
    },
  );
  Map<String, Object> of(String id) => shortcutOf(lib, lib.note(id)!);

  test("a pinned note's name: its title, else its first line, else its kind", () {
    expect(of('titled')['title'], 'Trip');
    expect(of('bodied')['title'], 'Call the plumber');
    expect(of('groceries')['title'], 'milk');
    expect(of('sketch')['title'], 'Drawing');
    expect(of('blank')['title'], 'Note');
  });

  test('its mark says list, drawing or note', () {
    expect(of('groceries')['kind'], 'list');
    expect(of('sketch')['kind'], 'drawing');
    expect(of('titled')['kind'], 'note');
  });

  test("its color is the note's, or the app icon's for none", () {
    expect(of('titled')['background'], noteScheme('teal', Brightness.light)!.primaryContainer.toARGB32());
    expect(of('blank')['background'], 0xFF2A1710);
    expect(of('blank')['glyph'], 0xFFE8A874);
  });

  test('shortcut links name note kinds', () {
    expect(newKindNamed('drawing'), NewKind.drawing);
    expect(newKindNamed('memo'), NewKind.memo);
    expect(newKindNamed('list'), NewKind.list);
    expect(newKindNamed('media'), NewKind.media);
    expect(newKindNamed('image'), NewKind.media);
    expect(newKindNamed('video'), NewKind.media);
    expect(newKindNamed('nope'), isNull);
    expect(NewKind.values.length, inInclusiveRange(2, 6));
  });
}
