// A live event stream that goes quiet without breaking, as a half-open
// connection does after a cable, Wi-Fi, VPN or relay drop, must be noticed
// and opened again; and one answer that stops part way must neither hang
// its caller nor keep live events from coming back.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';

const testFingerprint =
    '4dfb70144de2d8426db3e500d194b1f7e2a5a7b727b4138fa5767b1192a2c50a';

const _event =
    'id: 1\nevent: camera.online\ndata: '
    '{"id":"1","type":"camera.online","at":"2026-12-15T10:00:00Z",'
    '"camera_id":1,"data":{"role":"hi"}}\n\n';

/// A server whose event stream and alarm list can be made to stall.
class _Server {
  late HttpServer server;
  int eventConnections = 0;
  int alarmReads = 0;

  /// Event streams the app closed while they were silent.
  int hungUp = 0;

  /// What the event stream does after its first event: 'silent' sends
  /// nothing more, 'ping' sends a comment every [pingEvery] for
  /// [pingFor], then ends; 'end' ends at once; 'no-headers' never sends
  /// its headers at all; 'late' sends its headers after 300 ms, then
  /// does as 'silent'; 'quiet' sends no event at all, only the comment
  /// that it is connected and then pings, as a quiet server does.
  String events = 'silent';
  Duration pingEvery = const Duration(milliseconds: 200);
  Duration pingFor = const Duration(seconds: 2);

  /// Whether the alarm list sends its headers and part of its body, then
  /// nothing more.
  bool stallAlarms = false;

  /// Whether the camera list comes slowly but steadily, as a large one
  /// does over a slow link: a piece every 100 ms for 1.5 s.
  bool slowCameras = false;
  final held = <HttpResponse>[];

  Future<Uri> start() async {
    final ctx = SecurityContext()
      ..useCertificateChain('test/fixtures/test.crt')
      ..usePrivateKey('test/fixtures/test.key');
    server = await HttpServer.bindSecure(InternetAddress.loopbackIPv4, 0, ctx);
    server.listen((req) async {
      final res = req.response;
      switch (req.uri.path) {
        case '/api/v1/events':
          eventConnections++;
          if (events == 'no-headers') {
            held.add(res);
            return;
          }
          if (events == 'late') {
            await Future<void>.delayed(const Duration(milliseconds: 300));
          }
          res.bufferOutput = false;
          res.headers.contentType = ContentType('text', 'event-stream');
          res.write(': connected\n\n');
          if (events != 'quiet') res.write(_event);
          await res.flush();
          switch (events) {
            case 'silent' || 'late':
              held.add(res);
              // Long after the app should have given up, see whether it
              // closed the connection: writing then fails.
              await Future<void>.delayed(const Duration(seconds: 2));
              try {
                for (var i = 0; i < 50; i++) {
                  res.write(': still here\n\n');
                  await res.flush();
                  await Future<void>.delayed(const Duration(milliseconds: 50));
                }
              } catch (_) {
                hungUp++;
              }
              return;
            case 'ping' || 'quiet':
              final end = DateTime.now().add(pingFor);
              while (DateTime.now().isBefore(end)) {
                await Future<void>.delayed(pingEvery);
                res.write(': ping\n\n');
                await res.flush();
              }
          }
        case '/api/v1/cameras' when slowCameras:
          res.bufferOutput = false;
          res.headers.contentType = ContentType.json;
          res.write('{"cameras": [');
          for (var i = 0; i < 15; i++) {
            await res.flush();
            await Future<void>.delayed(const Duration(milliseconds: 100));
            res.write(' ' * 1024);
          }
          res.write('{"id": 1, "name": "Gate", "streams": []}]}');
        case '/api/v1/cameras':
          res.write(
            jsonEncode({
              'cameras': [
                {'id': 1, 'name': 'Gate', 'streams': []},
              ],
            }),
          );
        case '/api/v1/status':
          res.write(
            jsonEncode({'available': true, 'running': true, 'streams': []}),
          );
        case '/api/v1/maps/1/image' || '/list':
          // A picture, or the media server's list of recordings, that
          // stops part way.
          res.bufferOutput = false;
          res.headers.contentLength = 4096;
          res.write('{"start"');
          await res.flush();
          held.add(res);
          return;
        case '/api/v1/media':
          res.write(jsonEncode({'available': true, 'streams': []}));
        case '/api/v1/alarms':
          alarmReads++;
          if (stallAlarms) {
            res.bufferOutput = false;
            res.headers.contentType = ContentType.json;
            res.headers.contentLength = 4096;
            res.write('{"alarms": [');
            await res.flush();
            held.add(res);
            return;
          }
          res.write(jsonEncode({'alarms': []}));
        default:
          res.statusCode = 404;
          res.write(jsonEncode({'error': 'not here'}));
      }
      try {
        await res.close();
      } catch (_) {
        // The app hung up first.
      }
    });
    return Uri.parse('https://127.0.0.1:${server.port}');
  }

  Future<void> stop() => server.close(force: true);
}

Future<void> _until(bool Function() ok, {Duration within = _wait}) async {
  final end = DateTime.now().add(within);
  while (!ok() && DateTime.now().isBefore(end)) {
    await Future<void>.delayed(const Duration(milliseconds: 20));
  }
}

const _wait = Duration(seconds: 10);

void main() {
  group('a live event stream that goes quiet', () {
    test('fails once nothing, not even a ping, has come for a while', () async {
      final s = _Server();
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..eventsIdle = const Duration(milliseconds: 500);
      addTearDown(c.close);
      final got = <String>[];
      final clock = Stopwatch()..start();
      await expectLater(
        c.events().map((e) => e.type).forEach(got.add),
        throwsA(isA<TimeoutException>()),
      );
      expect(got, ['camera.online']);
      expect(clock.elapsed, lessThan(const Duration(seconds: 5)));
      // The dead connection is closed, not left open.
      await _until(() => s.hungUp > 0);
      expect(s.hungUp, 1);
    });

    test('stays open while pings keep coming', () async {
      final s = _Server()..events = 'ping';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..eventsIdle = const Duration(milliseconds: 600);
      addTearDown(c.close);
      // Pings every 200 ms for 2 s: well past the 600 ms limit, but never
      // quiet for that long, so it ends as the server ends it.
      final got = await c.events().map((e) => e.type).toList();
      expect(got, ['camera.online']);
    });

    test('fails when the answer never starts', () async {
      final s = _Server()..events = 'no-headers';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..eventsIdle = const Duration(milliseconds: 500);
      addTearDown(c.close);
      await expectLater(
        c.events().drain<void>(),
        throwsA(isA<TimeoutException>()),
      );
    });

    test('is opened again, and the board says so meanwhile', () async {
      final s = _Server();
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..eventsIdle = const Duration(milliseconds: 500);
      addTearDown(c.close);
      final board = Board(c, retryDelay: const Duration(milliseconds: 300));
      addTearDown(board.dispose);
      await board.start();
      await _until(() => board.live);
      expect(board.live, isTrue);
      final shown = <bool>[];
      board.addListener(() {
        if (shown.isEmpty || shown.last != board.live) shown.add(board.live);
      });
      await _until(() => s.eventConnections >= 2 && board.live);
      expect(s.eventConnections, greaterThanOrEqualTo(2));
      expect(board.live, isTrue);
      // Reconnecting once the stream went quiet, then live again on the
      // new stream.
      expect(shown.take(2), [false, true]);
    });
  });

  group('a quiet server', () {
    test('is live as soon as its stream opens, with no event yet', () async {
      final s = _Server()..events = 'quiet';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't';
      addTearDown(c.close);
      final board = Board(c);
      addTearDown(board.dispose);
      await board.start();
      await _until(() => board.live);
      expect(board.live, isTrue);
      expect(board.recent, isEmpty);
      expect(s.eventConnections, 1);
    });

    test('says when its stream opened, and only once', () async {
      final s = _Server()..events = 'quiet';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't';
      addTearDown(c.close);
      var opened = 0;
      final sub = c.events(onOpen: () => opened++).listen((_) {});
      addTearDown(sub.cancel);
      await _until(() => opened > 0);
      await Future<void>.delayed(const Duration(milliseconds: 500));
      expect(opened, 1);
    });

    test('a stream given up before it opens says nothing', () async {
      final s = _Server()..events = 'late';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't';
      addTearDown(c.close);
      var opened = 0;
      final sub = c.events(onOpen: () => opened++).listen((_) {});
      await Future<void>.delayed(const Duration(milliseconds: 50));
      unawaited(sub.cancel());
      await Future<void>.delayed(const Duration(milliseconds: 600));
      expect(opened, 0);
    });
  });

  group('a live event stream given up while it opens', () {
    test('closes its connection once it opens', () async {
      final s = _Server()..events = 'late';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't';
      addTearDown(c.close);
      // As a board that closes, or a fleet whose other server failed,
      // before the answer came.
      final sub = c.events().listen((_) {});
      await Future<void>.delayed(const Duration(milliseconds: 50));
      unawaited(sub.cancel());
      await _until(() => s.hungUp > 0);
      expect(s.hungUp, 1, reason: 'not left open with nobody reading it');
    });

    test('tells nobody when it fails afterwards', () async {
      final s = _Server()..events = 'no-headers';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..eventsIdle = const Duration(milliseconds: 300);
      addTearDown(c.close);
      final sub = c.events().listen((_) {});
      await Future<void>.delayed(const Duration(milliseconds: 50));
      unawaited(sub.cancel());
      // Its time runs out after it was given up: that is no error of the
      // app's, so nothing may report one.
      await Future<void>.delayed(const Duration(milliseconds: 600));
    });
  });

  group('an answer that stops part way', () {
    test('fails in time instead of hanging', () async {
      final s = _Server()..stallAlarms = true;
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..requestTimeout = const Duration(milliseconds: 500);
      addTearDown(c.close);
      final clock = Stopwatch()..start();
      await expectLater(c.alarms(), throwsA(isA<TimeoutException>()));
      expect(clock.elapsed, lessThan(const Duration(seconds: 5)));
      // Other calls go on working.
      expect(await c.cameras(), hasLength(1));
    });

    test('still arrives while it keeps coming, however long', () async {
      // A large answer over a slow link, such as a relay on a mobile
      // connection, takes longer than an answer may take to start.
      final s = _Server()..slowCameras = true;
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't'
        ..requestTimeout = const Duration(milliseconds: 500);
      addTearDown(c.close);
      expect(await c.cameras(), hasLength(1));
    });

    test(
      'fails in time when it is a picture or a list of recordings',
      () async {
        final s = _Server();
        final base = await s.start();
        addTearDown(s.stop);
        final c = ApiClient(base, pinnedFingerprint: testFingerprint)
          ..token = 't'
          ..username = 'john'
          ..requestTimeout = const Duration(milliseconds: 500);
        addTearDown(c.close);
        final clock = Stopwatch()..start();
        await expectLater(c.mapImage(1), throwsA(isA<TimeoutException>()));
        final day = DateTime.utc(2026, 12, 15);
        await expectLater(
          c.recordings(base.port, 'cam1_hi', day, day),
          throwsA(isA<TimeoutException>()),
        );
        expect(clock.elapsed, lessThan(const Duration(seconds: 5)));
      },
    );

    test('does not keep live events from coming back', () async {
      final s = _Server()..events = 'end';
      final base = await s.start();
      addTearDown(s.stop);
      final c = ApiClient(base, pinnedFingerprint: testFingerprint)
        ..token = 't';
      addTearDown(c.close);
      final board = Board(
        c,
        retryDelay: const Duration(milliseconds: 100),
        maxRetryDelay: const Duration(milliseconds: 300),
      );
      addTearDown(board.dispose);
      await board.start();
      // From now on the alarm list stalls once its headers are sent, so
      // each catch-up after a reconnect waits on it.
      s.stallAlarms = true;
      await _until(() => s.eventConnections >= 4);
      expect(s.eventConnections, greaterThanOrEqualTo(4));
    });
  });
}
