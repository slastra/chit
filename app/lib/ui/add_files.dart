/// Adding files to notes: where they come from (gallery, camera, voice
/// memo, file picker), the add button, and a new note made of files.
library;

import 'dart:async';

import 'package:desktop_drop/desktop_drop.dart';
import 'package:file_picker/file_picker.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:http/http.dart' as http;
import 'package:image_picker/image_picker.dart';
import 'package:material_ui/material_ui.dart';
import 'package:record/record.dart';

import '../core/protocol.dart';
import '../core/reminders.dart';
import '../data/local_files.dart' as files;
import '../data/media.dart';
import '../drawing/editor.dart';
import '../state/providers.dart';
import 'note_routes.dart';
import 'create.dart' show newNoteDefaults;
import 'expressive.dart';
import 'feedback.dart';
import 'layout.dart';
import 'media_deck.dart';
import 'theme.dart';

bool get _android => !kIsWeb && defaultTargetPlatform == TargetPlatform.android;

/// Where new files come from.
enum AddSource {
  media('Photo or video', Icons.photo_library_outlined),
  photo('Take photo', Icons.photo_camera_outlined),
  video('Record video', Icons.videocam_outlined),
  memo('Voice memo', Icons.mic_none),
  drawing('Drawing', Icons.draw_outlined),
  file('File', Icons.attach_file);

  const AddSource(this.label, this.icon);
  final String label;
  final IconData icon;

  /// The camera is Android's (the system camera, through image_picker).
  bool get available => switch (this) {
    photo || video => _android,
    _ => true,
  };

  static List<AddSource> get offered => values.where((s) => s.available).toList();
}

// native builds only: the web picks through the browser's own dialog
Future<NewFile> _fromXFile(XFile f) async => (name: f.name, size: await f.length(), path: f.path, bytes: null);

Future<NewFile> _fromPicked(PlatformFile f) async =>
    (name: f.name, size: await f.length() ?? 0, path: f.path, bytes: f.path == null ? await f.readAsBytes() : null);

/// The browser's file dialog: each file an object URL, read only when it is
/// kept (straight into IndexedDB, never whole into memory).
Future<List<NewFile>> _browserFiles(String accept) async => [
  for (final f in await files.pickBrowserFiles(accept: accept)) (name: f.name, size: f.size, path: f.url, bytes: null),
];

/// Asks for files from [source]; empty when the user backs out.
Future<List<NewFile>> pickFrom(BuildContext context, AddSource source) async {
  final images = ImagePicker();
  if (kIsWeb) {
    switch (source) {
      case AddSource.media:
        return _browserFiles('image/*,video/*');
      case AddSource.file:
        return _browserFiles('');
      case AddSource.photo || AddSource.video || AddSource.memo || AddSource.drawing:
        break; // the memo and drawing are made in the app; the camera is Android's
    }
  }
  switch (source) {
    case AddSource.media:
      if (_android) return Future.wait((await images.pickMultipleMedia()).map(_fromXFile));
      return Future.wait((await FilePicker.pickFiles(type: FileType.media)).map(_fromPicked));
    case AddSource.photo:
      final f = await images.pickImage(source: ImageSource.camera);
      return f == null ? const [] : [await _fromXFile(f)];
    case AddSource.video:
      final f = await images.pickVideo(source: ImageSource.camera);
      return f == null ? const [] : [await _fromXFile(f)];
    case AddSource.memo:
      final memo = await _recordVoiceMemo(context);
      return memo == null ? const [] : [memo];
    case AddSource.drawing:
      // Adopt a colored note's theme when drawing from a colored note, but
      // keep the root app surface on uncolored notes (including desktop panes).
      final root = Theme.of(Navigator.of(context, rootNavigator: true).context);
      final local = Theme.of(context);
      final adopt = local.colorScheme.primary != root.colorScheme.primary ? local : null;
      final drawn = await openDrawing(context, theme: adopt);
      return drawn == null ? const [] : [drawn];
    case AddSource.file:
      return Future.wait((await FilePicker.pickFiles()).map(_fromPicked));
  }
}

/// The Add button for the note's toolbar: the ways to add a file, as a menu
/// on expanded windows and a bottom sheet on compact ones (like the palette).
class AddButton extends StatelessWidget {
  const AddButton({super.key, required this.onPick});
  final ValueChanged<AddSource> onPick;

  @override
  Widget build(BuildContext context) {
    const icon = Icon(Icons.add_box_outlined);
    if (isExpanded(context)) {
      return MenuAnchor(
        style: segmentedMenuStyle,
        builder: (context, ctl, _) =>
            IconButton(tooltip: 'Add', icon: icon, onPressed: () => ctl.isOpen ? ctl.close() : ctl.open()),
        menuChildren: [
          SegmentedMenu(
            groups: [
              [
                for (final s in AddSource.offered)
                  SegmentedMenuItem(icon: s.icon, label: s.label, onPressed: () => onPick(s)),
              ],
            ],
          ),
        ],
      );
    }
    return IconButton(
      tooltip: 'Add',
      icon: icon,
      onPressed: () => showModalBottomSheet<void>(
        context: context,
        showDragHandle: true,
        builder: (sheet) => SafeArea(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              SegmentedList(
                children: [
                  for (final s in AddSource.offered)
                    ListTile(
                      leading: Icon(s.icon),
                      title: Text(s.label),
                      onTap: () {
                        Navigator.pop(sheet);
                        onPick(s);
                      },
                    ),
                ],
              ),
              const SizedBox(height: 16),
            ],
          ),
        ),
      ),
    );
  }
}

/// Tells the user when one or more files exceeded [maxAttachmentSize].
void reportTooBig(List<String> names) {
  if (names.isEmpty) return;
  showMessage(
    names.length == 1
        ? '${names.first} is over the ${maxAttachmentSize >> 20} MB limit'
        : '${names.length} files are over the ${maxAttachmentSize >> 20} MB limit',
  );
}

/// Queues [picked] on [note] and says which files were too large.
Future<void> attachTo(BuildContext context, String note, List<NewFile> picked) async {
  if (picked.isEmpty) return;
  final c = ProviderScope.containerOf(context);
  reportTooBig(await attachFiles(c.read(replicaProvider), c.read(engineProvider), note, picked));
}

/// A new note holding [picked], opened. Oversized files are reported without
/// creating an empty note if none remain.
Future<void> newNoteWithFiles(BuildContext context, List<NewFile> picked) async {
  if (picked.isEmpty) return;
  final valid = [for (final f in picked) if (f.size <= maxAttachmentSize) f];
  reportTooBig([for (final f in picked) if (f.size > maxAttachmentSize) f.name]);
  if (valid.isEmpty) return;
  final engine = ProviderScope.containerOf(context).read(engineProvider);
  if (engine == null) return;
  final id = randomId();
  final defaults = newNoteDefaults.value;
  final remindAt = defaults.remind ? reminderPresets(DateTime.now()).first.at : null;
  await engine.edit([
    engine.op(Collections.notes, id, 'kind', 'text'),
    if (defaults.label != null) engine.op(Collections.noteState, id, 'labels', [defaults.label!]),
    if (remindAt != null) engine.op(Collections.noteState, id, 'reminder', reminderWire(remindAt)),
  ]);
  if (!context.mounted) return;
  await attachTo(context, id, valid);
  if (context.mounted) await openNote(context, '/note/$id');
}

/// Wraps [child] in a desktop/web file drop target with a consistent
/// primary-container overlay and safe file reading (skipping unreadable items
/// such as dropped folders, and falling back to bytes when a path is empty).
class FileDropZone extends StatefulWidget {
  const FileDropZone({
    super.key,
    required this.enabled,
    required this.label,
    required this.onDrop,
    required this.child,
    this.margin = const EdgeInsets.all(12),
    this.radius = 20,
  });

  final bool enabled;
  final String label;
  final Future<void> Function(List<NewFile> files) onDrop;
  final Widget child;
  final EdgeInsets margin;
  final double radius;

  @override
  State<FileDropZone> createState() => _FileDropZoneState();
}

class _FileDropZoneState extends State<FileDropZone> {
  bool _dropping = false;

  @override
  void didUpdateWidget(FileDropZone old) {
    super.didUpdateWidget(old);
    if (!widget.enabled && _dropping) _dropping = false;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return DropTarget(
      enable: widget.enabled,
      onDragEntered: (_) => setState(() => _dropping = true),
      onDragExited: (_) => setState(() => _dropping = false),
      onDragDone: (d) async {
        setState(() => _dropping = false);
        final picked = <NewFile>[];
        var skipped = 0;
        for (final f in d.files) {
          try {
            if (f.path.isEmpty) {
              final bytes = await f.readAsBytes();
              picked.add((name: f.name, size: bytes.length, path: null, bytes: bytes));
            } else {
              picked.add((name: f.name, size: await f.length(), path: f.path, bytes: null));
            }
          } catch (_) {
            skipped++;
          }
        }
        if (skipped > 0) {
          showMessage(skipped == 1 ? "Couldn't read dropped item" : "Couldn't read $skipped dropped items");
        }
        if (mounted && picked.isNotEmpty) await widget.onDrop(picked);
      },
      child: Stack(
        children: [
          widget.child,
          if (_dropping)
            Positioned.fill(
              child: IgnorePointer(
                child: Container(
                  margin: widget.margin,
                  decoration: BoxDecoration(
                    color: theme.colorScheme.primaryContainer.withValues(alpha: 0.85),
                    borderRadius: BorderRadius.circular(widget.radius),
                    border: Border.all(color: theme.colorScheme.primary, width: 2),
                  ),
                  alignment: Alignment.center,
                  child: Text(
                    widget.label,
                    style: theme.textTheme.titleMediumEmphasized?.copyWith(color: theme.colorScheme.onPrimaryContainer),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// Records a voice memo: a dialog on expanded windows, a bottom sheet on
/// compact ones. Null when cancelled or the microphone is refused.
Future<NewFile?> _recordVoiceMemo(BuildContext context) {
  // nothing outside closes it: a stray tap would lose the recording
  return showAdaptive<NewFile>(context, dismissible: false, maxHeight: 400, build: (_, _) => const _MemoRecorder());
}

class _MemoRecorder extends StatefulWidget {
  const _MemoRecorder();

  @override
  State<_MemoRecorder> createState() => _MemoRecorderState();
}

class _MemoRecorderState extends State<_MemoRecorder> {
  final _rec = AudioRecorder();
  DateTime? _started;
  Timer? _tick;
  StreamSubscription<Amplitude>? _levels;
  double _level = 0;
  String _ext = 'm4a';
  String? _error;
  bool _saving = false;

  @override
  void initState() {
    super.initState();
    unawaited(_start());
  }

  Future<void> _start() async {
    try {
      if (!await _rec.hasPermission()) {
        if (mounted) setState(() => _error = 'chit needs the microphone to record.');
        return;
      }
      if (!mounted) return;
      // AAC in m4a where the platform has it; Opus, then WAV, otherwise
      var encoder = AudioEncoder.aacLc;
      for (final (e, ext) in [(AudioEncoder.aacLc, 'm4a'), (AudioEncoder.opus, 'ogg'), (AudioEncoder.wav, 'wav')]) {
        if (await _rec.isEncoderSupported(e)) {
          encoder = e;
          _ext = ext;
          break;
        }
      }
      if (!mounted) return;
      await _rec.start(RecordConfig(encoder: encoder, numChannels: 1), path: await files.recordingPath(_ext));
      if (!mounted) {
        unawaited(_rec.stop());
        return;
      }
      _started = DateTime.now();
      _levels = _rec.onAmplitudeChanged(const Duration(milliseconds: 120)).listen((a) {
        // dBFS to 0..1 over a 50 dB range
        if (mounted) setState(() => _level = ((a.current + 50) / 50).clamp(0.0, 1.0));
      });
      _tick = Timer.periodic(const Duration(milliseconds: 250), (_) {
        if (mounted) setState(() {});
      });
      setState(() {});
    } catch (e) {
      if (mounted) setState(() => _error = "Couldn't start recording.");
    }
  }

  Future<void> _finish({required bool keep}) async {
    setState(() => _saving = keep);
    _tick?.cancel();
    await _levels?.cancel();
    try {
      final where = await _rec.stop();
      if (!mounted) return;
      if (!keep || where == null || where.isEmpty) {
        Navigator.pop(context);
        return;
      }
      final now = DateTime.now();
      final name = '$voiceMemoName, ${DateFormatLite.stamp(now)}.$_ext';
      if (kIsWeb) {
        // the web recorder hands back a blob URL
        final bytes = (await http.get(Uri.parse(where))).bodyBytes;
        if (mounted) Navigator.pop(context, (name: name, size: bytes.length, path: null, bytes: bytes) as NewFile);
        return;
      }
      final size = await files.sizeOf(where);
      if (mounted) Navigator.pop(context, (name: name, size: size, path: where, bytes: null) as NewFile);
    } catch (_) {
      if (!mounted) return;
      showMessage("Couldn't save the recording");
      Navigator.pop(context);
    }
  }

  @override
  void dispose() {
    _tick?.cancel();
    unawaited(_levels?.cancel());
    unawaited(_rec.dispose());
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final elapsed = _started == null ? Duration.zero : DateTime.now().difference(_started!);
    return Padding(
      padding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 360),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Icon(_error == null ? Icons.mic : Icons.mic_off_outlined, color: scheme.secondary, size: 24),
            const SizedBox(height: 16),
            Text(
              _error == null ? 'Recording' : "Can't record",
              textAlign: TextAlign.center,
              style: theme.textTheme.headlineSmallEmphasized,
            ),
            const SizedBox(height: 16),
            if (_error case final e?)
              Text(
                e,
                textAlign: TextAlign.center,
                style: TextStyle(color: scheme.onSurfaceVariant),
              )
            else ...[
              Text(
                formatDuration(elapsed),
                textAlign: TextAlign.center,
                style: theme.textTheme.displaySmallEmphasized?.copyWith(
                  fontFeatures: const [FontFeature.tabularFigures()],
                ),
              ),
              const SizedBox(height: 16),
              Semantics(
                label: 'Input level',
                child: LinearProgressIndicator(value: _level, minHeight: 8, borderRadius: BorderRadius.circular(4)),
              ),
            ],
            const SizedBox(height: 24),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              spacing: 8,
              children: [
                TextButton(
                  onPressed: _saving ? null : () => _finish(keep: false),
                  child: Text(_error == null ? 'Cancel' : 'Close'),
                ),
                // a dialog's actions are text buttons (Material's dialog spec)
                if (_error == null)
                  TextButton(onPressed: _saving ? null : () => _finish(keep: true), child: const Text('Save')),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

/// "Nov 26 10.45", without pulling a locale into a file name (and with no
/// colon, which some file systems refuse).
abstract final class DateFormatLite {
  static const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  static String stamp(DateTime d) =>
      '${_months[d.month - 1]} ${d.day} ${d.hour.toString().padLeft(2, '0')}.${d.minute.toString().padLeft(2, '0')}';
}
