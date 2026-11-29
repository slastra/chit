// The web page's launch screen (index.html), taken away once the app has
// drawn over it; native builds have none to take away.
export 'launch_screen_io.dart' if (dart.library.js_interop) 'launch_screen_web.dart';
