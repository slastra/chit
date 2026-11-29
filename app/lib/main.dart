import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_web_plugins/url_strategy.dart';
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import 'state/providers.dart';
import 'ui/app.dart';
import 'ui/brand.dart';
import 'ui/feedback.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // the web app's addresses are plain paths (/note/…, /invite/…), which
  // the server answers with the app; elsewhere this does nothing
  usePathUrlStrategy();
  // libmpv on Linux, the platform players elsewhere: video and audio
  MediaKit.ensureInitialized();
  // files the server turned away, said once in a snackbar
  uploadFailures.stream.listen(showMessage);
  await precacheChitMark();
  runApp(const ProviderScope(child: ChitApp()));
}
