/// A queued file on its way out, sent a piece at a time. Native builds read
/// each piece from the app's own copy ([read]). The web keeps the browser's
/// own file (a Blob in IndexedDB, named by [stored]) and hands the browser
/// a slice of it per piece, which it reads from disk as it sends and
/// reports real progress on; [read] is then null.
final class UploadBody {
  const UploadBody(Stream<List<int>> Function(int start, int end) this.read, this.length) : stored = null;
  const UploadBody.stored(String this.stored, this.length) : read = null;

  /// The bytes from [start] up to [end].
  final Stream<List<int>> Function(int start, int end)? read;
  final String? stored;
  final int length;
}
