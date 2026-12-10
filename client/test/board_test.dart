import 'dart:async';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';

class FakeSource implements VmsSource {
  List<Camera> cams = [
    const Camera(
      id: 1,
      name: 'Front',
      manufacturer: 'Avigilon',
      model: 'H3A',
      streams: [],
    ),
    const Camera(
      id: 2,
      name: 'Yard',
      manufacturer: 'Axis',
      model: 'P3268-LVE',
      streams: [],
    ),
  ];
  ServerStatus st = const ServerStatus(
    available: true,
    streams: [
      StreamStatus(
        cameraId: 1,
        role: 'hi',
        online: true,
        recording: true,
        viewers: 0,
      ),
      StreamStatus(
        cameraId: 2,
        role: 'hi',
        online: false,
        recording: false,
        viewers: 0,
      ),
    ],
  );
  final feed = StreamController<VmsEvent>.broadcast();
  int cameraLoads = 0;

  @override
  Future<List<Camera>> cameras() async {
    cameraLoads++;
    return cams;
  }

  @override
  Future<ServerStatus> status() async => st;

  @override
  Future<MediaInfo> mediaInfo() async => const MediaInfo(
    available: true,
    streams: [
      StreamPath(
        cameraId: 1,
        role: 'hi',
        path: 'cam1_hi',
        width: 2048,
        height: 1536,
        encoding: 'H264',
      ),
      StreamPath(
        cameraId: 1,
        role: 'lo',
        path: 'cam1_lo',
        width: 640,
        height: 480,
        encoding: 'H264',
      ),
      StreamPath(
        cameraId: 2,
        role: 'hi',
        path: 'cam2_hi',
        width: 3840,
        height: 2160,
        encoding: 'H265',
      ),
    ],
  );

  @override
  Stream<VmsEvent> events() => feed.stream;
}

VmsEvent ev(String type, int cam, [String role = 'hi']) => VmsEvent(
  id: 'x',
  type: type,
  at: DateTime.now(),
  cameraId: cam,
  data: {'role': role},
);

void main() {
  test('tiles follow status and events', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    expect(board.tiles.map((t) => t.online), [true, false]);
    expect(board.tiles.map((t) => t.recording), [true, false]);
    // Tiles use the small stream when there is one, full screen the best.
    expect(board.media.tileStream(1)?.path, 'cam1_lo');
    expect(board.media.fullStream(1)?.path, 'cam1_hi');
    expect(board.media.tileStream(2)?.path, 'cam2_hi');
    expect(board.media.tileStream(3), isNull);

    src.feed.add(ev('camera.offline', 1));
    src.feed.add(ev('camera.online', 2));
    src.feed.add(ev('recording.started', 2));
    await Future<void>.delayed(Duration.zero);
    expect(board.live, isTrue);
    expect(board.tiles.map((t) => t.online), [false, true]);
    expect(board.tiles.map((t) => t.recording), [true, true]);
    expect(board.recent.first.type, 'recording.started');

    // Adding a camera reloads the list.
    src.cams = [
      ...src.cams,
      const Camera(
        id: 3,
        name: 'Gate',
        manufacturer: '',
        model: '',
        streams: [],
      ),
    ];
    src.feed.add(ev('camera.added', 3));
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    expect(board.tiles, hasLength(3));
    board.dispose();
  });

  test('state is unknown without a media server', () async {
    final src = FakeSource()
      ..st = const ServerStatus(available: false, streams: []);
    final board = Board(src);
    await board.refresh();
    expect(board.tiles.map((t) => t.online), [null, null]);
    board.dispose();
  });

  test('reconnects and reloads after the event stream ends', () async {
    final src = FakeSource();
    final board = Board(src, retryDelay: const Duration(milliseconds: 10));
    await board.start();
    expect(src.cameraLoads, 1);
    await src.feed.close();
    await Future<void>.delayed(const Duration(milliseconds: 50));
    // A closed stream ends at once, so it may have retried more than once.
    expect(src.cameraLoads, greaterThanOrEqualTo(2));
    board.dispose();
  });
}
