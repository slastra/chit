import 'dart:convert';

import 'package:chit/ui/reset_page.dart';
import 'package:flutter_test/flutter_test.dart';

String jwt(Map<String, Object> claims) {
  String part(Object o) => base64Url.encode(utf8.encode(jsonEncode(o))).replaceAll('=', '');
  return '${part({'alg': 'HS256', 'typ': 'JWT'})}.${part(claims)}.signature';
}

void main() {
  test('a reset token says whose account and until when', () {
    final c = resetClaims(jwt({'email': 'ana@example.com', 'exp': 1800000000, 'type': 'passwordReset'}));
    expect(c?.email, 'ana@example.com');
    expect(c?.expires, DateTime.fromMillisecondsSinceEpoch(1800000000 * 1000));
  });

  test('anything else is no token', () {
    expect(resetClaims('not-a-token'), isNull);
    expect(resetClaims('a.b.c'), isNull);
    expect(resetClaims(jwt({'exp': 1800000000})), isNull);
  });
}
