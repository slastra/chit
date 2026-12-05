import 'dart:convert';
import 'dart:io';

import 'package:chit/core/describe.dart';
import 'package:chit/core/protocol.dart';
import 'package:flutter_test/flutter_test.dart';

/// The same fixture and sentences as chit's internal/describe test: the
/// phone's notifications must say what the desk's toasts say.
void main() {
  test('sentences match the Go describer', () {
    final dir = '../internal/describe/testdata';
    final fx = jsonDecode(File('$dir/fixture.json').readAsStringSync()) as Map<String, Object?>;
    final want = (jsonDecode(File('$dir/sentences.json').readAsStringSync()) as List).cast<Map<String, Object?>>();
    final snap = (fx['snapshot']! as Map).cast<String, Object?>();
    List<Json> list(String k) => [
      ...((snap[k] as List?) ?? const []).cast<Map<Object?, Object?>>().map((m) => m.cast<String, Object?>()),
    ];
    final d = Describer(
      notes: list('notes').map(Note.new).toList(),
      items: list('items').map(Item.new).toList(),
      members: list('members').map(Member.new).toList(),
      attachments: list('attachments').map(Attachment.new).toList(),
      names: (fx['names']! as Map).cast<String, String>(),
      me: fx['me']! as String,
    );
    final changes = (fx['changes']! as List).cast<Map<Object?, Object?>>().map((m) => Change.fromJson(m.cast()));
    final got = [for (final c in changes) (note: d.noteOf(c), sentence: d.describe(c))];
    for (final (i, g) in got.indexed) {
      expect('${g.note}\t${g.sentence}', '${want[i]['note']}\t${want[i]['sentence']}', reason: 'change $i');
    }
    expect(got, hasLength(want.length));
  });

  test('sensitive field sentences match Go describer', () {
    final d = Describer(
      notes: [
        Note({'id': 'note00000000001', 'title': 'House Wi-Fi', 'sensitive': 'auto'}),
      ],
      items: const [],
      members: const [],
      attachments: const [],
      names: const {'u1': 'Shaun', 'u2': 'Angelica'},
      me: 'u1',
    );
    expect(
      d.describe(
        const Change(
          seq: 1,
          kind: ChangeKind.set,
          collection: Collections.notes,
          record: 'note00000000001',
          field: 'sensitive',
          value: 'user',
          by: 'u2',
        ),
      ),
      'Angelica marked House Wi-Fi sensitive',
    );
    expect(
      d.describe(
        const Change(
          seq: 2,
          kind: ChangeKind.set,
          collection: Collections.notes,
          record: 'note00000000001',
          field: 'sensitive',
          value: 'off',
          by: 'u1',
        ),
      ),
      'You cleared sensitive on House Wi-Fi',
    );
    expect(
      d.describe(
        const Change(
          seq: 3,
          kind: ChangeKind.set,
          collection: Collections.notes,
          record: 'note00000000001',
          field: 'sensitive',
          value: 'auto',
          by: '',
        ),
      ),
      '',
    );
    final locked = Note({'id': 'n1', 'sensitive': 'auto'});
    expect(locked.isSensitive, isTrue);
    expect(locked.isAutoSensitive, isTrue);
    final unlocked = Note({'id': 'n2', 'sensitive': 'off'});
    expect(unlocked.isSensitive, isFalse);
    expect(unlocked.isAutoSensitive, isFalse);
  });
}
