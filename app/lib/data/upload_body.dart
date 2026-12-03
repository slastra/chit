/// A queued file on its way out. Native builds stream it from the app's
/// own copy. The web keeps the browser's own file (a Blob in IndexedDB,
/// named by [stored]) and hands it to the browser whole, which reads it from
/// disk as it sends and reports real progress; [stream] is then null.
final class UploadBody {
  const UploadBody(Stream<List<int>> this.stream, this.length) : stored = null;
  const UploadBody.stored(String this.stored, this.length) : stream = null;

  final Stream<List<int>>? stream;
  final String? stored;
  final int length;
}
