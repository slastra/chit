import 'package:material_ui/material_ui.dart';

import 'brand.dart';
import 'layout.dart';
import 'theme.dart';

/// The frame around signing in, joining and resetting a password, in
/// Material 3's sign-in pattern: the mark, a headline and a line saying
/// what this is; then the fields; then the actions, the main one on the
/// end. On a phone it is one column on the surface. From medium width it
/// sits on a large rounded card over a tinted background, and on an
/// expanded window the card splits in two, the headline to the start and
/// the form to the end.
class AuthLayout extends StatelessWidget {
  const AuthLayout({
    super.key,
    required this.title,
    this.subtitle,
    this.header,
    this.body,
    this.actions,
    this.footnote,
  });

  final String title;
  final String? subtitle;

  /// Under the subtitle: the server chip on the sign-in page.
  final Widget? header;

  /// The fields, or what stands in for them (a spinner, a notice); none
  /// when the page is only a message and its action.
  final Widget? body;

  /// The row under the fields, as [authActions] builds it.
  final Widget? actions;

  /// A quiet line under the actions.
  final Widget? footnote;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final width = MediaQuery.sizeOf(context).width;
    final wide = isExpanded(context);
    final card = width >= 600;

    final head = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const ChitMark(size: 48),
        const SizedBox(height: 24),
        Text(title, style: wide ? theme.textTheme.displaySmallEmphasized : theme.textTheme.headlineMediumEmphasized),
        if (subtitle != null) ...[
          const SizedBox(height: 12),
          Text(subtitle!, style: theme.textTheme.bodyLarge?.copyWith(color: scheme.onSurfaceVariant)),
        ],
        if (header != null) ...[const SizedBox(height: 20), header!],
      ],
    );
    final form = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ?body,
        if (actions != null) ...[SizedBox(height: body == null ? 0 : 32), actions!],
        if (footnote != null) ...[const SizedBox(height: 24), footnote!],
      ],
    );

    if (!card) {
      return Scaffold(
        backgroundColor: scheme.surface,
        body: SafeArea(
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(24, 40, 24, 24),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [head, const SizedBox(height: 32), form],
            ),
          ),
        ),
      );
    }
    final content = wide
        ? Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: head),
              const SizedBox(width: 48),
              Expanded(child: form),
            ],
          )
        : Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [head, const SizedBox(height: 32), form],
          );
    return Scaffold(
      backgroundColor: scheme.surfaceContainer,
      body: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(24),
            child: ConstrainedBox(
              constraints: BoxConstraints(maxWidth: wide ? 1040 : 560),
              child: DecoratedBox(
                decoration: BoxDecoration(
                  color: scheme.surfaceContainerLowest,
                  borderRadius: BorderRadius.circular(28 * _factor(context)), // extra large
                ),
                child: Padding(padding: EdgeInsets.all(wide ? 48 : 36), child: content),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// The theme's shape scale factor, read back from its medium corner (cards).
double _factor(BuildContext context) => cardRadius(context).topLeft.x / 12;

/// A field as these pages draw it: Material 3's outlined text field, its
/// corner the scale's extra small, with a leading icon.
InputDecoration authField(
  BuildContext context,
  String label,
  IconData icon, {
  String? error,
  String? helper,
  Widget? suffix,
}) {
  final r = BorderRadius.circular(4 * _factor(context));
  return InputDecoration(
    labelText: label,
    prefixIcon: Icon(icon),
    suffixIcon: suffix,
    errorText: error,
    helperText: error == null ? helper : null,
    border: OutlineInputBorder(borderRadius: r),
  );
}

/// The actions row: an optional text button at the start (another way
/// out), the main filled button at the end.
Widget authActions({Widget? secondary, required Widget primary}) => Row(
  children: [
    ?secondary,
    const Spacer(),
    primary,
  ],
);
