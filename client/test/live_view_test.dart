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
      MockStreamHandler.inline(onListen: (args, events) {}),
    );
  }

  Widget view(ApiClient client, {String path = 'cam1_lo', bool on = true}) =>
      MaterialApp(
        home: TickerMode(
          enabled: on,
          child: LiveView(client: client, port: 8889, path: path),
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
