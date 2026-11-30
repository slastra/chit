import 'package:chit/ui/face.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('fnv1a matches the 32-bit reference values', () {
    expect(fnv1a(''), 0x811c9dc5);
    expect(fnv1a('a'), 0xe40c292c);
    expect(fnv1a('foobar'), 0xbf9cf968);
  });

  testWidgets('a face paints at any size', (tester) async {
    for (final size in [22.0, 40.0, 96.0]) {
      await tester.pumpWidget(Center(child: Face(id: 'u1Riley', size: size)));
      expect(tester.getSize(find.byType(Face)), Size.square(size));
    }
  });
}
