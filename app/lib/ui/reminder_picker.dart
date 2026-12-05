import 'dart:async';

import 'package:intl/intl.dart';
import 'package:material_ui/material_ui.dart';

import '../core/reminders.dart';
import 'expressive.dart';
import 'layout.dart';
import 'theme.dart';

/// Asks for a reminder date and time with Material's pickers. Null when
/// cancelled.
Future<DateTime?> _pickReminder(BuildContext context, {DateTime? initial}) async {
  final now = DateTime.now();
  final start = initial != null && initial.isAfter(now) ? initial : now.add(const Duration(hours: 1));
  final day = await showDatePicker(
    context: context,
    initialDate: start,
    firstDate: DateTime(now.year, now.month, now.day),
    lastDate: now.add(const Duration(days: 365 * 5)),
    helpText: 'Remind me on',
  );
  if (day == null || !context.mounted) return null;
  final defaultTime = initial != null
      ? TimeOfDay.fromDateTime(initial)
      : (DateUtils.isSameDay(day, now) ? TimeOfDay.fromDateTime(start) : const TimeOfDay(hour: 8, minute: 0));
  final time = await showTimePicker(
    context: context,
    initialTime: defaultTime,
    helpText: 'Remind me at',
  );
  if (time == null) return null;
  return DateTime(day.year, day.month, day.day, time.hour, time.minute);
}

/// The ways to set a reminder: a few presets, a date and time of your own,
/// and removing one that is set.
List<({String label, String detail, IconData icon, FutureOr<void> Function(BuildContext) run})> _choices({
  required DateTime? current,
  required ValueChanged<DateTime> onSet,
  required VoidCallback onClear,
}) => [
  for (final p in reminderPresets(DateTime.now()))
    (label: p.label, detail: DateFormat.E().add_j().format(p.at), icon: Icons.schedule, run: (_) => onSet(p.at)),
  (
    label: 'Pick a date and time',
    detail: '',
    icon: Icons.event_outlined,
    run: (context) async {
      final at = await _pickReminder(context, initial: current);
      if (at != null) onSet(at);
    },
  ),
  if (current != null) (label: 'Remove reminder', detail: '', icon: Icons.alarm_off, run: (_) => onClear()),
];

/// The reminder choices as a segmented menu (a menu button's, a context menu's).
List<Widget> reminderMenuItems(
  BuildContext context, {
  required DateTime? current,
  required ValueChanged<DateTime> onSet,
  required VoidCallback onClear,
}) {
  final choices = _choices(current: current, onSet: onSet, onClear: onClear);
  final main = current == null ? choices : choices.sublist(0, choices.length - 1);
  final remove = current == null ? null : choices.last;
  return [
    SegmentedMenu(
      groups: [
        [
          for (final c in main)
            SegmentedMenuItem(
              icon: c.icon,
              label: c.label,
              trailing: c.detail.isEmpty ? null : Text(c.detail),
              onPressed: () => c.run(context),
            ),
        ],
        if (remove != null)
          [SegmentedMenuItem(icon: remove.icon, label: remove.label, onPressed: () => remove.run(context))],
      ],
    ),
  ];
}

/// The note's reminder button: a menu beside it on expanded windows, a
/// bottom sheet on compact ones. Filled while a reminder is set.
class ReminderButton extends StatefulWidget {
  const ReminderButton({super.key, required this.current, required this.onSet, required this.onClear});
  final DateTime? current;
  final ValueChanged<DateTime> onSet;
  final VoidCallback onClear;

  @override
  State<ReminderButton> createState() => _ReminderButtonState();
}

class _ReminderButtonState extends State<ReminderButton> {
  @override
  Widget build(BuildContext context) {
    final current = widget.current;
    final tooltip = current == null ? 'Remind me' : 'Reminder: ${reminderLabel(current)}';
    final icon = Icon(current == null ? Icons.add_alarm_outlined : Icons.alarm);
    if (isExpanded(context)) {
      return MenuAnchor(
        style: segmentedMenuStyle,
        // Refresh presets relative to DateTime.now() each time the menu opens.
        onOpen: () => setState(() {}),
        builder: (context, menu, _) => IconButton(
          tooltip: tooltip,
          isSelected: current != null,
          icon: icon,
          onPressed: () => menu.isOpen ? menu.close() : menu.open(),
        ),
        menuChildren: reminderMenuItems(context, current: current, onSet: widget.onSet, onClear: widget.onClear),
      );
    }
    return IconButton(
      tooltip: tooltip,
      isSelected: current != null,
      icon: icon,
      onPressed: () => showReminderSheet(context, current: current, onSet: widget.onSet, onClear: widget.onClear),
    );
  }
}

/// The reminder choices as an adaptive dialog (expanded) or bottom sheet
/// (compact).
Future<void> showReminderSheet(
  BuildContext context, {
  required DateTime? current,
  required ValueChanged<DateTime> onSet,
  required VoidCallback onClear,
}) => showAdaptive<void>(
  context,
  maxHeight: 460,
  build: (sheet, inDialog) => SafeArea(
    top: false,
    child: Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: EdgeInsets.fromLTRB(24, inDialog ? 24 : 0, 24, 16),
          child: Text('Remind me', style: Theme.of(sheet).textTheme.headlineSmallEmphasized),
        ),
        SegmentedList(
          children: [
            for (final c in _choices(current: current, onSet: onSet, onClear: onClear))
              ListTile(
                leading: Icon(c.icon),
                title: Text(c.label),
                trailing: c.detail.isEmpty ? null : Text(c.detail),
                onTap: () {
                  Navigator.pop(sheet);
                  c.run(context);
                },
              ),
          ],
        ),
        const SizedBox(height: 16),
      ],
    ),
  ),
);
