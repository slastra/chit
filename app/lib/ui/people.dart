import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../state/providers.dart';
import 'face.dart';

/// A person's name for [id] from the household list, or a placeholder.
String nameOf(List<Person> people, String id) {
  final p = people.where((p) => p.id == id).firstOrNull;
  return p == null ? 'Someone' : p.display;
}

/// A person's email, when the server shows it (empty otherwise, and when
/// it is already their name).
String emailOf(List<Person> people, String id) {
  final p = people.where((p) => p.id == id).firstOrNull;
  return p == null || p.name.isEmpty ? '' : p.email;
}

/// A person's face (face.dart), drawn from their id, so each person looks
/// the same everywhere.
class PersonAvatar extends ConsumerWidget {
  const PersonAvatar({super.key, required this.id, this.radius = 16, this.ring, this.name});
  final String id;
  final double radius;

  /// An outline in this color (avatars overlapping on a card).
  final Color? ring;

  /// What a screen reader says, when the household list may not have it
  /// (the signed-in person themselves).
  final String? name;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final label = name ?? nameOf(ref.watch(peopleProvider).value ?? const <Person>[], id);
    final face = Face(id: id, size: radius * 2);
    return Semantics(
      label: label,
      excludeSemantics: true,
      child: ring == null
          ? face
          : Container(
              padding: const EdgeInsets.all(2),
              decoration: BoxDecoration(shape: BoxShape.circle, color: ring),
              child: face,
            ),
    );
  }
}
