import 'dart:async';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/video/live_view.dart';
import 'package:amax_vms/video/rtsp_tunnel.dart';
import 'package:amax_vms/video/seen.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:material_ui/material_ui.dart';

/// A peer connection that only records what is done to it.
class FakePeer extends Fake implements RTCPeerConnection {
  FakePeer(this.n);

  final int n;
  bool closed = false, disposed = false;
  String? remote;

  @override
  Function(RTCTrackEvent event)? onTrack;
  @override
  Function(RTCPeerConnectionState state)? onConnectionState;
  @override
  Function(RTCIceGatheringState state)? onIceGatheringState;

  @override
  Future<RTCRtpTransceiver> addTransceiver({
    MediaStreamTrack? track,
    RTCRtpMediaType? kind,
    RTCRtpTransceiverInit? init,
  }) async => FakeTransceiver();

  @override
  Future<RTCSessionDescription> createOffer([
    Map<String, dynamic>? constraints,
  ]) async => RTCSessionDescription('offer $n', 'offer');

  @override
  Future<void> setLocalDescription(RTCSessionDescription d) async {
    onIceGatheringState?.call(
      RTCIceGatheringState.RTCIceGatheringStateComplete,
    );
  }

  @override
  Future<RTCSessionDescription?> getLocalDescription() async =>
      RTCSessionDescription('offer $n', 'offer');

  @override
  Future<void> setRemoteDescription(RTCSessionDescription d) async {
    remote = d.sdp;
  }

  @override
  Future<void> close() async => closed = true;

  @override
  Future<void> dispose() async => disposed = true;
}

class FakeTransceiver extends Fake implements RTCRtpTransceiver {}

/// A media server that answers each offer only when the test says so.
class WhepServer extends ApiClient {
  WhepServer() : super(Uri.parse('https://10.0.0.1:8443'));

  final offers = <(String, Completer<WhepAnswer>)>[];
  final ended = <Uri>[];

  @override
  Future<WhepAnswer> whepOffer(int port, String path, String offerSdp) {
    final c = Completer<WhepAnswer>();
    offers.add((path, c));
    return c.future;
  }

  @override
  Future<void> whepClose(Uri session) async => ended.add(session);

  void answer(int i) =>
      offers[i].$2.complete(WhepAnswer('answer $i', Uri.parse('/s/$i')));

  /// Whether the API still takes the sign-in, as the media server can't
  /// say: it turns a stream down the same way when busy.
  bool signedIn = true;
  int checks = 0;

  @override
  Future<bool> stillSignedIn() async {
    checks++;
    if (!signedIn) markSessionEnded();
    return signedIn;
  }
}

void main() {
  late List<FakePeer> peers;

  setUp(() {
    peers = [];
    createPeer = (config) async {
      final p = FakePeer(peers.length);
      peers.add(p);
      return p;
    };
  });

  tearDown(() => createPeer = createPeerConnection);

  /// The renderer's events, to show a picture.
  MockStreamHandlerEventSink? frames;

  /// The native side of the video renderer.
  void fakeRenderer(WidgetTester tester) {
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(
      const MethodChannel('FlutterWebRTC.Method'),
      (call) async => switch (call.method) {
        'createVideoRenderer' => {'textureId': 1},
        _ => null,
      },
    );
    messenger.setMockStreamHandler(
      const EventChannel('FlutterWebRTC/Texture1'),
      MockStreamHandler.inline(
        onListen: (args, events) {
          frames = events;
        },
      ),
    );
  }

  /// The picture shows.
  Future<void> picture(WidgetTester tester) async {
    frames!.success({'event': 'didFirstFrameRendered'});
    await tester.pump();
  }

  Widget view(
    ApiClient client, {
    String path = 'cam1_lo',
    bool on = true,
    String? fallbackPath,
  }) => MaterialApp(
    home: TickerMode(
      enabled: on,
      child: LiveView(
        client: client,
        port: 8889,
        path: path,
        fallbackPath: fallbackPath,
      ),
    ),
  );

  testWidgets('a reconnect ends the old peer connection for good', (
    tester,
  ) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    expect(peers, hasLength(1));
    server.answer(0);
    await tester.pump();
    expect(peers[0].remote, 'answer 0');

    peers[0].onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateFailed,
    );
    await tester.pump();
    expect(peers[0].closed, isTrue);
    expect(peers[0].disposed, isTrue, reason: 'native side freed');
    expect(peers[0].onConnectionState, isNull);
    expect(server.ended, [Uri.parse('/s/0')]);
    await tester.pump(const Duration(seconds: 2));
    expect(peers, hasLength(2), reason: 'connects again');
    await tester.pumpWidget(const SizedBox());
    expect(peers[1].disposed, isTrue);
  });

  testWidgets('a connect overtaken by a newer one leaves it alone', (
    tester,
  ) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    expect(server.offers, hasLength(1));

    // Another stream is asked for while the first is still connecting.
    await tester.pumpWidget(view(server, path: 'cam1_hi'));
    await tester.pump(Duration.zero);
    expect(peers[0].disposed, isTrue);
    expect(server.offers.map((o) => o.$1), ['cam1_lo', 'cam1_hi']);

    // The first one fails late: the second carries on.
    server.offers[0].$2.completeError(const ApiException(500, 'busy'));
    await tester.pump();
    expect(peers[1].closed, isFalse);
    expect(find.text('busy'), findsNothing);
    server.answer(1);
    await tester.pump();
    expect(peers[1].remote, 'answer 1');
    await tester.pump(const Duration(seconds: 30));
    expect(peers, hasLength(2), reason: 'no reconnect');
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a short drop is given a moment to come back', (tester) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    server.answer(0);
    await tester.pump();
    final pc = peers[0];

    pc.onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateDisconnected,
    );
    await tester.pump(const Duration(seconds: 2));
    pc.onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateConnected,
    );
    await tester.pump(const Duration(seconds: 10));
    expect(pc.closed, isFalse);
    expect(peers, hasLength(1));

    pc.onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateDisconnected,
    );
    await tester.pump(LiveView.dropGrace);
    expect(pc.disposed, isTrue);
    expect(find.text('The stream stopped. Reconnecting.'), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a stream that played and ends reconnects once at once, '
      'quietly', (tester) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    server.answer(0);
    await tester.pump();
    peers[0].onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateConnected,
    );
    await picture(tester);
    await tester.pump(const Duration(minutes: 10));

    // The server ends it, as it does to check the sign-in again (MEDIA-1).
    peers[0].onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateFailed,
    );
    await tester.pump();
    expect(peers[0].disposed, isTrue);
    await tester.pump(Duration.zero);
    expect(peers, hasLength(2), reason: 'at once, not after 2 seconds');
    expect(find.text('The stream stopped. Reconnecting.'), findsNothing);

    // Only once: if that one fails before a picture, it says so and
    // waits longer each time.
    server.offers[1].$2.completeError(const ApiException(404, 'not yet'));
    await tester.pump();
    expect(find.text('not yet'), findsOneWidget);
    await tester.pump(const Duration(seconds: 1));
    expect(peers, hasLength(2));
    await tester.pump(const Duration(seconds: 1));
    expect(peers, hasLength(3));

    // Back to playing, a later end reconnects quietly again.
    server.answer(2);
    await tester.pump();
    await picture(tester);
    await tester.pump(const Duration(minutes: 1));
    peers[2].onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateDisconnected,
    );
    await tester.pump(LiveView.dropGrace);
    expect(peers, hasLength(4));
    expect(find.text('The stream stopped. Reconnecting.'), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a stream that ends just after it starts waits as before', (
    tester,
  ) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    server.answer(0);
    await tester.pump();
    await picture(tester);
    // A picture for a moment only, as from a camera that keeps dropping:
    // no reconnecting at once over and over.
    peers[0].onConnectionState!(
      RTCPeerConnectionState.RTCPeerConnectionStateFailed,
    );
    await tester.pump();
    expect(find.text('The stream stopped. Reconnecting.'), findsOneWidget);
    expect(peers, hasLength(1));
    await tester.pump(const Duration(seconds: 2));
    expect(peers, hasLength(2));
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a stream turned down because the sign-in ended stops', (
    tester,
  ) async {
    fakeRenderer(tester);
    final server = WhepServer()..signedIn = false;
    await tester.pumpWidget(view(server, fallbackPath: 'cam1_lo2'));
    await tester.pump();
    server.offers[0].$2.completeError(const ApiException(401, 'turned down'));
    await tester.pump();
    await tester.pump();
    expect(server.checks, 1);
    expect(
      find.text('Your sign-in has ended. Sign in again to watch.'),
      findsOneWidget,
    );
    await tester.pump(const Duration(minutes: 5));
    expect(server.offers, hasLength(1), reason: 'no more tries');
    expect(peers.every((p) => p.disposed), isTrue);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a busy server still gets the small stream', (tester) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server, fallbackPath: 'cam1_lo2'));
    await tester.pump();
    server.offers[0].$2.completeError(const ApiException(401, 'turned down'));
    await tester.pump(const Duration(seconds: 1));
    expect(server.offers.map((o) => o.$1), ['cam1_lo', 'cam1_lo2']);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('when the API ends the sign-in, the video stops too', (
    tester,
  ) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    server.answer(0);
    await tester.pump();
    await picture(tester);

    server.markSessionEnded();
    await tester.pump();
    expect(peers[0].disposed, isTrue);
    expect(server.ended, [Uri.parse('/s/0')]);
    expect(
      find.text('Your sign-in has ended. Sign in again to watch.'),
      findsOneWidget,
    );
    // Covered and shown again, it still doesn't try.
    await tester.pumpWidget(view(server, on: false));
    await tester.pump(const Duration(seconds: 3));
    await tester.pumpWidget(view(server));
    await tester.pump(const Duration(minutes: 1));
    expect(peers, hasLength(1));
    expect(
      find.text('Your sign-in has ended. Sign in again to watch.'),
      findsOneWidget,
    );
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('covered, it stops after a moment and starts again on return', (
    tester,
  ) async {
    fakeRenderer(tester);
    final server = WhepServer();
    await tester.pumpWidget(view(server));
    await tester.pump();
    server.answer(0);
    await tester.pump();

    // A quick look away keeps playing.
    await tester.pumpWidget(view(server, on: false));
    await tester.pump(const Duration(seconds: 1));
    await tester.pumpWidget(view(server));
    await tester.pump(const Duration(seconds: 5));
    expect(peers, hasLength(1));
    expect(peers[0].closed, isFalse);

    await tester.pumpWidget(view(server, on: false));
    await tester.pump(const Duration(seconds: 3));
    expect(peers[0].disposed, isTrue);
    await tester.pump(const Duration(minutes: 1));
    expect(peers, hasLength(1), reason: 'nothing while covered');

    await tester.pumpWidget(view(server));
    await tester.pump(Duration.zero);
    expect(peers, hasLength(2));
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('a view is wanted while it shows and the app is in front', (
    tester,
  ) async {
    final heard = <bool>[];
    final seen = StreamWhenSeen(heard.add);
    addTearDown(seen.dispose);
    seen.onScreen(false);
    expect(seen.wanted, isFalse, reason: 'starts hidden, says nothing');
    seen.onScreen(true);
    expect(heard, [true]);

    seen.onScreen(false);
    await tester.pump(const Duration(seconds: 1));
    expect(seen.wanted, isTrue, reason: 'a moment to come back');
    await tester.pump(const Duration(seconds: 1));
    expect(heard, [true, false]);

    seen.onScreen(true);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    await tester.pump(const Duration(seconds: 3));
    expect(heard, [true, false, true, false]);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    expect(heard.last, isTrue);
  });

  test('errors shown on a tile leave the sign-in out', () {
    const token = 'tok/en+1';
    expect(
      withoutSignIn(
        'Failed to open rtsp://john:tok%2Fen%2B1@127.0.0.1:5555/cam1_lo. '
        'Token tok/en+1',
        token,
      ),
      'Failed to open rtsp://127.0.0.1:5555/cam1_lo. Token …',
    );
    expect(withoutSignIn('no picture', null), 'no picture');
  });
}
