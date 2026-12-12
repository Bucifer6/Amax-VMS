import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_device.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeDevice implements CameraDeviceSource {
  FakeDevice({this.pictureError = '', this.quality});
  final String pictureError;
  final double? quality;
  final calls = <String>[];

  @override
  Future<CameraDeviceSettings> cameraSettings(int cameraId) async =>
      CameraDeviceSettings(
        webPage: 'http://10.0.0.9/',
        picture: pictureError.isNotEmpty
            ? null
            : const PictureSettings(
                brightness: 50,
                contrast: 50,
                saturation: 50,
                sharpness: 40,
                irCut: 'AUTO',
                wdr: 'OFF',
                wdrLevel: 50,
                backlight: 'OFF',
              ),
        pictureOptions: const PictureOptions(
          brightness: SettingRange(0, 100),
          contrast: SettingRange(0, 100),
          saturation: SettingRange(0, 100),
          sharpness: SettingRange(0, 100),
          wdrLevel: SettingRange(0, 100),
          irCut: ['ON', 'OFF', 'AUTO'],
          wdr: ['OFF', 'ON'],
          backlight: ['OFF', 'ON'],
        ),
        pictureError: pictureError,
        streams: [
          StreamSettings(
            token: 'v1',
            name: 'Primary',
            encoding: 'H264',
            width: 2048,
            height: 1536,
            frameRate: 20,
            bitrate: 4000,
            gop: 40,
            quality: quality,
            sizes: const [(2048, 1536), (1920, 1080), (1280, 720)],
            frameRates: const SettingRange(1, 30),
            gops: const SettingRange(1, 250),
            bitrates: const SettingRange(64, 16000),
            qualities: quality == null ? null : const SettingRange(1, 10),
          ),
        ],
      );

  @override
  Future<void> setPicture(int cameraId, PictureSettings change) async =>
      calls.add('picture ${change.toJson()}');

  @override
  Future<void> setStream(
    int cameraId,
    String token, {
    int width = 0,
    int height = 0,
    int frameRate = 0,
    int bitrate = 0,
    int gop = 0,
    double? quality,
  }) async => calls.add(
    'stream $token $width $height $frameRate $bitrate $gop $quality',
  );
}

const cam = Camera(
  id: 4,
  name: 'Gate',
  manufacturer: 'Axis',
  model: 'P3268',
  streams: [],
);

Widget host(FakeDevice src, {OpenWebPage? open}) => MaterialApp(
  home: Scaffold(
    body: CameraDeviceDialog(
      source: src,
      camera: cam,
      openWebPage: open ?? (_) async => true,
    ),
  ),
);

void main() {
  testWidgets('picture changes send only what changed', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = FakeDevice();
    Uri? opened;
    await tester.pumpWidget(
      host(
        src,
        open: (u) async {
          opened = u;
          return true;
        },
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Picture and streams: Gate'), findsOneWidget);
    await tester.tap(find.text('Night'));
    await tester.tap(find.text('Wide dynamic range'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save picture settings'));
    await tester.pumpAndSettle();
    expect(src.calls, ['picture {ir_cut: OFF, wdr: ON, wdr_level: 50.0}']);

    await tester.tap(find.text('Open camera web page'));
    expect(opened, Uri.parse('http://10.0.0.9/'));
  });

  testWidgets('stream changes send the new size and bitrate', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = FakeDevice();
    await tester.pumpWidget(host(src));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Streams'));
    await tester.pumpAndSettle();
    await tester.tap(find.textContaining('2048 × 1536').last);
    await tester.pumpAndSettle();
    await tester.tap(find.textContaining('1920 × 1080').last);
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Max bit rate (kbit/s)'),
      '3000',
    );
    // The recorded stream below full resolution is pointed out.
    expect(find.textContaining('should be at full resolution'), findsOneWidget);
    await tester.ensureVisible(find.text('Save stream'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save stream'));
    await tester.pumpAndSettle();
    expect(src.calls, ['stream v1 1920 1080 0 3000 0 null']);
  });

  testWidgets('streams show bandwidth, key frame period and quality', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = FakeDevice(quality: 6);
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: CameraStreamsForm(
            source: src,
            cameraId: 4,
            streams: (await src.cameraSettings(4)).streams,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(
      find.text('Total camera bandwidth: 4.00 Mbit/s at most'),
      findsOneWidget,
    );
    expect(find.text('Recorded'), findsOneWidget);
    // 40 frames at 20 fps: a key frame every 2 seconds.
    expect(find.text('2.00 seconds'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Key frame every (frames)'),
      '20',
    );
    await tester.pump();
    expect(find.text('1.00 second'), findsOneWidget);
    await tester.tap(find.text('6'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('10 (best)').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save stream'));
    await tester.pumpAndSettle();
    expect(src.calls, ['stream v1 0 0 0 0 20 10.0']);
  });

  testWidgets('a camera without picture settings says so', (tester) async {
    final src = FakeDevice(pictureError: 'use its web page');
    await tester.pumpWidget(host(src));
    await tester.pumpAndSettle();
    expect(find.text('use its web page'), findsOneWidget);
  });
}
