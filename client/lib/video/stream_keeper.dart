import 'dart:async';

import '../api/client.dart';

/// What a live view shows once its sign-in has ended.
const signedOutText = 'Your sign-in has ended. Sign in again to watch.';

/// Helps a live view decide what to do when its stream stops, shared by
/// the WebRTC view and the media player view.
///
/// Servers after 0.19.0 end open streams now and then (at most every 12
/// hours, and at once when a user is signed out, disabled or loses a
/// camera) so the media server checks the sign-in again. A stream that
/// played for [settle] and then ends is reconnected once at once, without
/// a message, which keeps a video wall playing through it. If the sign-in
/// has ended, the view stops for good and says so, instead of trying
/// again and again.
class StreamKeeper {
  StreamKeeper(this.client, {required this.onSignedOut}) {
    _sub = client.onSessionEnded.listen((_) => _signOut());
  }

  final ApiClient client;

  /// Called once when the sign-in ends: the view stops streaming and
  /// shows [signedOutText].
  final void Function() onSignedOut;

  /// How long a picture must have shown for an end to be reconnected
  /// quietly; a stream that keeps dropping just after it starts waits
  /// longer each time instead.
  static const settle = Duration(seconds: 5);

  late final StreamSubscription<void> _sub;
  Timer? _settling;
  bool _settled = false, _told = false;

  /// Whether the sign-in has ended: the view should not connect again.
  bool get signedOut => _told || client.sessionEnded;

  /// The picture shows.
  void picture() {
    _settling?.cancel();
    _settling = Timer(settle, () => _settled = true);
  }

  /// The stream has ended: whether to reconnect at once, quietly. That is
  /// once for each picture that showed for [settle].
  bool quietReconnect() {
    final quiet = _settled && !signedOut;
    stopped();
    return quiet;
  }

  /// The stream was stopped or torn down: no picture now.
  void stopped() {
    _settling?.cancel();
    _settled = false;
  }

  /// Asks the API whether the sign-in still holds, as the media server
  /// turns a stream down the same way when it is busy. Returns false, and
  /// stops the view, when it has ended.
  Future<bool> check() async {
    if (await client.stillSignedIn()) return true;
    _signOut();
    return false;
  }

  void _signOut() {
    if (_told) return;
    _told = true;
    stopped();
    onSignedOut();
  }

  void dispose() {
    _told = true;
    _settling?.cancel();
    _sub.cancel();
  }
}
