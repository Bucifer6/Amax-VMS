import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/recording_strip.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

StreamPath _stream(int cameraId, String path) => StreamPath(
  cameraId: cameraId,
  role: 'hi',
  path: path,
  width: 1920,
  height: 1080,
  encoding: 'H264',
);

void main() {
  testWidgets('the strip loads again for another camera with the same path', (
    tester,
  ) async {
    // Camera 1 on the home server and camera 1 on the second server both
    // record to "cam1_hi".
    final asked = <int>[];
    Widget strip(StreamPath s) => MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: RecordingStrip(
          key: ValueKey(s.path),
          stream: s,
          load: (s, from, to) async {
            asked.add(s.cameraId);
            return s.cameraId == 1
                ? const <RecordingSpan>[]
                : [RecordingSpan(from, const Duration(hours: 1))];
          },
          alarms: const [],
          onSeek: (_) {},
        ),
      ),
    );
    await tester.pumpWidget(strip(_stream(1, 'cam1_hi')));
    await tester.pump();
    expect(find.text('No recordings on this day'), findsOneWidget);

    await tester.pumpWidget(strip(_stream(siteStride + 1, 'cam1_hi')));
    await tester.pump();
    expect(asked, [1, siteStride + 1]);
    expect(find.text('Recorded footage'), findsOneWidget);

    // Rebuilding with the same camera doesn't ask again.
    await tester.pumpWidget(strip(_stream(siteStride + 1, 'cam1_hi')));
    await tester.pump();
    expect(asked, hasLength(2));
  });

  testWidgets('the strip says why history is unavailable and tries again', (
    tester,
  ) async {
    var calls = 0;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: RecordingStrip(
            stream: _stream(1, 'cam1_hi'),
            load: (s, from, to) async {
              if (++calls == 1) {
                throw ApiException(500, 'The server could not read it.');
              }
              return [RecordingSpan(from, const Duration(hours: 1))];
            },
            alarms: const [],
            onSeek: (_) {},
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Recording history unavailable'), findsOneWidget);
    expect(find.byTooltip('The server could not read it.'), findsOneWidget);

    await tester.tap(find.byTooltip('Refresh recording history'));
    await tester.pump();
    await tester.pump();
    expect(calls, 2);
    expect(find.text('Recorded footage'), findsOneWidget);
  });
}
