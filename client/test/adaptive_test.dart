import 'package:amax_vms/api/models.dart';
import 'package:flutter_test/flutter_test.dart';

StreamPath s(String role, int w, String enc) => StreamPath(
  cameraId: 1,
  role: role,
  path: 'cam1_$role',
  width: w,
  height: w * 9 ~/ 16,
  encoding: enc,
);

void main() {
  test('H.264 camera: small tiles get lo, large ones hi', () {
    final m = MediaInfo.fromJson({
      'available': true,
      'playback_port': 9000,
      'retention_days': 14,
      'streams': [
        {
          'camera_id': 1,
          'role': 'hi',
          'path': 'cam1_hi',
          'width': 1920,
          'height': 1080,
          'encoding': 'H264',
        },
        {
          'camera_id': 1,
          'role': 'lo',
          'path': 'cam1_lo',
          'width': 640,
          'height': 360,
          'encoding': 'H264',
        },
      ],
    });
    expect(m.playbackPort, 9000);
    expect(m.retentionDays, 14);
    expect(m.liveFor(1, 480)?.role, 'lo');
    expect(m.liveFor(1, 800)?.role, 'lo'); // 25% upscaling is fine
    expect(m.liveFor(1, 900)?.role, 'hi');
    expect(m.liveFull(1)?.role, 'hi');
  });

  test('H.265 camera: live uses the H.264 copy, recordings keep hi', () {
    final m = MediaInfo(
      available: true,
      streams: [
        s('hi', 3840, 'H265'),
        s('lo', 640, 'H264'),
        s('web', 1920, 'H264'),
      ],
    );
    expect(m.liveFull(1)?.role, 'web');
    expect(m.liveFor(1, 2000)?.role, 'web');
    expect(m.liveFor(1, 300)?.role, 'lo');
    expect(m.fullStream(1)?.role, 'hi');
  });

  test('H.265 camera without a copy falls back to lo, then hi', () {
    final m = MediaInfo(
      available: true,
      streams: [s('hi', 3840, 'H265'), s('lo', 640, 'H264')],
    );
    expect(m.liveFor(1, 3000)?.role, 'lo');
    final only = MediaInfo(available: true, streams: [s('hi', 3840, 'H265')]);
    expect(only.liveFull(1)?.role, 'hi');
  });
}
