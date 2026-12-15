import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/video/stream_keeper.dart';
import 'package:flutter_test/flutter_test.dart';

/// A client whose API says whether the sign-in still holds.
class SignInClient extends ApiClient {
  SignInClient() : super(Uri.parse('https://10.0.0.1:8443'));

  bool signedIn = true;
  int checks = 0;

  @override
  Future<bool> stillSignedIn() async {
    checks++;
    if (!signedIn) markSessionEnded();
    return signedIn;
  }
}

// The decisions both live views make when a stream stops: the WebRTC
// view's are also tested through the view (live_view_test.dart); the
// media player view can't run in tests, as it needs libmpv.

void main() {
  late SignInClient client;
  late StreamKeeper keeper;
  late int stops;

  setUp(() {
    client = SignInClient();
    stops = 0;
    keeper = StreamKeeper(client, onSignedOut: () => stops++);
  });
  tearDown(() => keeper.dispose());

  testWidgets('a stream that played a while reconnects quietly, once', (
    tester,
  ) async {
    expect(keeper.quietReconnect(), isFalse, reason: 'never played');
    keeper.picture();
    await tester.pump(const Duration(seconds: 4));
    expect(keeper.quietReconnect(), isFalse, reason: 'only just started');

    keeper.picture();
    await tester.pump(StreamKeeper.settle);
    expect(keeper.quietReconnect(), isTrue);
    expect(keeper.quietReconnect(), isFalse, reason: 'used up');

    // Covered or moved to another camera: nothing to reconnect.
    keeper.picture();
    await tester.pump(const Duration(minutes: 1));
    keeper.stopped();
    expect(keeper.quietReconnect(), isFalse);
  });

  testWidgets('a turned-down stream asks the API, and stops when the '
      'sign-in has ended', (tester) async {
    expect(await keeper.check(), isTrue);
    expect(stops, 0);
    expect(keeper.signedOut, isFalse);

    client.signedIn = false;
    keeper.picture();
    await tester.pump(const Duration(minutes: 1));
    expect(await keeper.check(), isFalse);
    expect(stops, 1);
    expect(keeper.signedOut, isTrue);
    expect(keeper.quietReconnect(), isFalse);
    await tester.pump();
    expect(stops, 1, reason: 'said once');
  });

  testWidgets('a sign-in the API ends elsewhere stops the view', (
    tester,
  ) async {
    client.markSessionEnded();
    await tester.pump();
    expect(stops, 1);
    expect(keeper.signedOut, isTrue);
    expect(client.checks, 0);
  });
}
