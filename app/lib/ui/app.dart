import 'dart:async';

import 'package:dynamic_color/dynamic_color.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:material_ui/material_ui.dart';

import '../core/protocol.dart';
import '../data/media.dart';
import '../data/sync.dart';
import '../state/providers.dart';
import 'audio_player.dart';
import 'brand.dart';
import 'create.dart' show newKindNamed, requestedNote;
import 'feedback.dart';
import 'phone_notifications.dart';
import 'share_in.dart';
import 'home_page.dart';
import 'home_shortcuts.dart';
import 'layout.dart';
import 'invite_page.dart';
import 'launch_screen.dart';
import 'reset_page.dart';
import 'login_page.dart';
import 'note_page.dart';
import 'note_routes.dart';
import 'theme.dart';
import 'theme_file.dart';
import 'system_colors.dart';
import 'theme_spec.dart';
import 'viewer.dart';

/// The desktop theme file, live (null: none, or on the web and phones).
final themeSpecProvider = StreamProvider<ThemeSpec?>((ref) => watchThemeSpec());

/// The app's navigator, for what lives above it (the mini player).
final _rootNavigator = GlobalKey<NavigatorState>(debugLabel: 'root');

final _router = Provider<GoRouter>((ref) {
  final refresh = ValueNotifier(0);
  ref.listen(sessionProvider, (_, _) => refresh.value++);
  ref.onDispose(refresh.dispose);
  return GoRouter(
    navigatorKey: _rootNavigator,
    refreshListenable: refresh,
    redirect: (context, state) {
      final session = ref.read(sessionProvider);
      if (session.isLoading) return null;
      final signedIn = session.value != null;
      // an invite's page works signed in or out (it says which), and so
      // does a password reset link
      final loc = state.matchedLocation;
      if (loc.startsWith('/invite/') || loc.startsWith('/reset/')) return null;
      final atLogin = state.matchedLocation == '/login';
      if (!signedIn) return atLogin ? null : '/login';
      return atLogin ? '/' : null;
    },
    routes: [
      // notes sit on the board: a note's link opened as it is (a reload on
      // the web, a link from elsewhere) gets the board under it. Pushes
      // build only their own page, so opening one from the app is the same
      GoRoute(
        path: '/',
        builder: (_, _) => const HomePage(),
        routes: [
          GoRoute(
            path: 'note/new',
            pageBuilder: (context, state) => _notePage(
              context,
              state,
              NoteOrigins.fresh,
              (pane) => NotePage(
                list: state.uri.queryParameters['list'] == '1',
                initialTitle: state.uri.queryParameters['title'] ?? '',
                initialBody: state.uri.queryParameters['text'] ?? '',
                inPane: pane,
              ),
            ),
          ),
          GoRoute(
            path: 'note/:id',
            pageBuilder: (context, state) => _notePage(
              context,
              state,
              state.pathParameters['id']!,
              (pane) => NotePage(noteId: state.pathParameters['id'], inPane: pane),
            ),
            routes: [
              // an attachment, full screen above everything, the detail
              // pane too
              GoRoute(
                path: 'file/:att',
                pageBuilder: (context, state) => MaterialPage(
                  key: state.pageKey,
                  fullscreenDialog: true,
                  child: ViewerPage(noteId: state.pathParameters['id']!, attachmentId: state.pathParameters['att']!),
                ),
              ),
            ],
          ),
        ],
      ),
      // home-screen shortcuts and the web app's: the board starts the note
      GoRoute(
        path: '/new/:kind',
        redirect: (_, state) {
          requestedNote.value = newKindNamed(state.pathParameters['kind'] ?? '');
          return '/';
        },
      ),
      GoRoute(path: '/login', builder: (_, _) => const LoginPage()),
      GoRoute(
        path: '/invite/:token',
        builder: (_, state) => InvitePage(token: state.pathParameters['token']!),
      ),
      GoRoute(
        path: '/reset/:token',
        builder: (_, state) => ResetPage(token: state.pathParameters['token']!),
      ),
    ],
  );
});

/// A note opens as the whole window on compact and medium ones, grown out
/// of its card, and in the detail pane beside the board on expanded ones
/// (note_routes.dart).
Page<void> _notePage(BuildContext context, GoRouterState state, String origin, Widget Function(bool pane) page) =>
    isExpanded(context)
    ? NotePanePage(key: state.pageKey, child: page(true))
    : NoteOpenPage(key: state.pageKey, origin: origin, child: page(false));

/// Android's own color scheme, read again whenever the app comes back to
/// the foreground (the wallpaper, and so the scheme, may have changed).
final systemSchemeProvider = FutureProvider<({ColorScheme light, ColorScheme dark})?>((ref) => systemSchemes());

class ChitApp extends ConsumerStatefulWidget {
  const ChitApp({super.key});

  @override
  ConsumerState<ChitApp> createState() => _ChitAppState();
}

class _ChitAppState extends ConsumerState<ChitApp> {
  late final AppLifecycleListener _lifecycle;
  late final _inbox = ShareInbox(_received);
  late final _notifications = PhoneNotifications(ref, open: (note) => _open('/note/$note'));
  late final _pinned = PinnedNotes(ref);

  /// Shares that came in before there was anyone signed in to keep them.
  final _held = <Shared>[];

  /// Whether the app is past its boot screen.
  bool _ready = false;

  /// A note asked for before the pages were there (a notification tapped
  /// to launch the app), opened once they are.
  String? _pendingOpen;

  /// Whether the first frame is still held for the colors.
  bool _frameHeld = true;
  Timer? _frameTimeout;

  /// Lets the first frame draw; once, whichever comes first, the colors or
  /// the timeout.
  void _release() {
    if (!_frameHeld) return;
    _frameHeld = false;
    _frameTimeout?.cancel();
    WidgetsBinding.instance.allowFirstFrame();
    // the web page's own launch screen, under the app by now
    WidgetsBinding.instance.addPostFrameCallback((_) => Timer(const Duration(milliseconds: 300), removeLaunchScreen));
  }

  /// Opens a note from outside the pages (a notification).
  void _open(String location) {
    final context = _rootNavigator.currentContext;
    if (context != null) {
      unawaited(openNote(context, location));
    } else {
      _pendingOpen = location;
    }
  }

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.deferFirstFrame();
    _frameTimeout = Timer(const Duration(seconds: 2), _release);

    _lifecycle = AppLifecycleListener(onResume: () => ref.invalidate(systemSchemeProvider));
    _inbox.start();
    unawaited(_notifications.start());
    _pinned.start();
  }

  @override
  void dispose() {
    _inbox.stop();
    _notifications.stop();
    _pinned.stop();
    _lifecycle.dispose();
    _release();
    super.dispose();
  }

  void _received(Shared share) {
    _held.add(share);
    _deliver();
  }

  /// Each share becomes a new note (its text, its files), opened; held
  /// until someone is signed in.
  Future<void> _deliver() async {
    final engine = ref.read(engineProvider);
    if (engine == null) return;
    while (_held.isNotEmpty) {
      final s = _held.removeAt(0);
      if (s.tooBig.isNotEmpty) {
        showMessage(
          s.tooBig.length == 1
              ? '${s.tooBig.first} is over the ${maxAttachmentSize >> 20} MB limit'
              : '${s.tooBig.length} files are over the ${maxAttachmentSize >> 20} MB limit',
        );
      }
      final text = noteTextOf(s.text, s.subject);
      if (text.title.isEmpty && text.body.isEmpty && s.files.isEmpty) continue;
      final id = randomId();
      await engine.edit([
        engine.op(Collections.notes, id, 'kind', 'text'),
        if (text.title.isNotEmpty) engine.op(Collections.notes, id, 'title', text.title),
        if (text.body.isNotEmpty) engine.op(Collections.notes, id, 'body', text.body),
      ]);
      if (s.files.isNotEmpty) await attachFiles(ref.read(replicaProvider), engine, id, s.files);
      if (mounted) unawaited(ref.read(_router).push('/note/$id'));
    }
  }

  @override
  Widget build(BuildContext context) {
    // a share held for sign-in goes out once someone is
    ref.listen(engineProvider, (_, engine) {
      if (engine != null && _held.isNotEmpty) unawaited(_deliver());
    });
    // The server turned the session away: back to sign-in.
    ref.listen(syncStatusProvider, (_, next) {
      if (next.value?.phase == SyncPhase.signedOut) ref.read(sessionProvider.notifier).signOut();
    });
    final spec = ref.watch(themeSpecProvider);
    final system = ref.watch(systemSchemeProvider);
    // Starting up: the colors, who is signed in, and (when someone is) the
    // notes on this device. Until the colors are known nothing is drawn,
    // so the launch screen (Android's splash, the web page's) stays up
    // rather than a frame in the wrong colors; until the rest is, the boot
    // screen does, rather than a flash of the board or sign-in.
    final session = ref.watch(sessionProvider.select((s) => (known: s.hasValue || s.hasError, user: s.value != null)));
    final notes = ref.watch(libraryProvider.select((l) => l.hasValue));
    if (_frameHeld && (spec.hasValue || spec.hasError) && (system.hasValue || system.hasError)) {
      scheduleMicrotask(_release);
    }
    final ready = session.known && (!session.user || notes);
    if (ready && !_ready) {
      _ready = true;
      // a notification tapped to launch the app opens its note now
      WidgetsBinding.instance.addPostFrameCallback((_) {
        final pending = _pendingOpen;
        _pendingOpen = null;
        if (pending != null) _open(pending);
      });
    }
    return DynamicColorBuilder(
      builder: (light, dark) => MaterialApp.router(
        title: 'chit',
        // the mini player docks below everything, snackbars included
        builder: (context, child) => AnimatedSwitcher(
          duration: Durations.medium2,
          switchInCurve: Easing.standardDecelerate,
          switchOutCurve: Easing.standardAccelerate,
          child: ready
              ? AudioDock(
                  key: const ValueKey('app'),
                  navigatorKey: _rootNavigator,
                  child: SnackbarHost(child: child ?? const SizedBox.shrink()),
                )
              : const BootScreen(key: ValueKey('boot')),
        ),
        debugShowCheckedModeBanner: false,
        // Where the colors come from, first match wins: the desktop's theme
        // file (it decides light or dark itself); Android's own scheme, as
        // is; the wallpaper palette (older Android); chit's seed.
        theme: _theme(spec.value, system.value?.light, light, Brightness.light),
        darkTheme: _theme(spec.value, system.value?.dark, dark, Brightness.dark),
        routerConfig: ref.watch(_router),
      ),
    );
  }

  static ThemeData _theme(ThemeSpec? spec, ColorScheme? system, ColorScheme? palette, Brightness b) => spec != null
      ? buildTheme(null, spec.brightness, spec)
      : system != null
      ? themeFor(system)
      : buildTheme(palette, b);
}

/// What shows while the app finds who is signed in and loads the notes on
/// this device: chit's mark, centered on the surface, where Android's
/// splash and the web page's had it, so the one gives way to the other
/// without a jump. Usually it is never seen; the first frame waits for
/// most of this.
class BootScreen extends StatelessWidget {
  const BootScreen({super.key});

  /// The mark's size here, on Android's splash (splash_icon.xml) and the
  /// web page's (index.html).
  static const markSize = 128.0;

  @override
  Widget build(BuildContext context) => ColoredBox(
    color: Theme.of(context).colorScheme.surface,
    child: const Center(child: ChitMark(size: markSize, semanticLabel: null)),
  );
}
