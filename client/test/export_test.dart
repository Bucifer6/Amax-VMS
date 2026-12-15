import 'package:amax_vms/api/mp4_clock.dart';
import 'package:amax_vms/screens/playback.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

List<int> _u32(int v) => [
  (v >> 24) & 255,
  (v >> 16) & 255,
  (v >> 8) & 255,
  v & 255,
];

List<int> _u64(int v) => [..._u32(v ~/ 0x100000000), ..._u32(v % 0x100000000)];

List<int> _box(String type, List<int> content) => [
  ..._u32(8 + content.length),
  ...type.codeUnits,
  ...content,
];

/// A moov with one track per (id, ticks per second).
List<int> _moov(List<(int, int)> tracks) => _box('moov', [
  ..._box('mvhd', List.filled(100, 0)),
  for (final (id, scale) in tracks)
    ..._box('trak', [
      ..._box('tkhd', [0, 0, 0, 3, ..._u32(0), ..._u32(0), ..._u32(id)]),
      ..._box('mdia', [
        ..._box('mdhd', [0, 0, 0, 0, ..._u32(0), ..._u32(0), ..._u32(scale)]),
      ]),
    ]),
]);

/// A fragment of [track] starting at [time] ticks, then its media data.
List<int> _fragment(int track, int time, {bool v1 = true}) => [
  ..._box('moof', [
    ..._box('mfhd', [0, 0, 0, 0, ..._u32(1)]),
    ..._box('traf', [
      ..._box('tfhd', [0, 2, 0, 0, ..._u32(track)]),
      ..._box(
        'tfdt',
        v1 ? [1, 0, 0, 0, ..._u64(time)] : [0, 0, 0, 0, ..._u32(time)],
      ),
    ]),
  ]),
  ..._box('mdat', List.filled(3000, 7)),
];

void _feed(Mp4Clock c, List<int> bytes, int piece) {
  for (var i = 0; i < bytes.length; i += piece) {
    c.add(
      bytes.sublist(i, i + piece > bytes.length ? bytes.length : i + piece),
    );
  }
}

void main() {
  test('the clock follows fragment times, whatever the pieces', () {
    // The decode times start where the recording was, not at 0.
    const base = 90000 * 3600;
    final file = [
      ..._box('ftyp', 'isom'.codeUnits),
      ..._moov([(1, 90000), (2, 48000)]),
      ..._fragment(1, base),
      ..._fragment(2, 48000 * 5000),
      ..._fragment(1, base + 90000 * 60),
      ..._fragment(2, 48000 * 5090, v1: false),
      ..._fragment(1, base + 90000 * 120),
    ];
    for (final piece in [1, 7, 4096, file.length]) {
      final c = Mp4Clock();
      _feed(c, file.sublist(0, file.length - 3000), piece);
      expect(c.received, const Duration(minutes: 2), reason: 'pieces $piece');
    }
  });

  test('the clock stays at zero before the first fragment', () {
    final c = Mp4Clock();
    c.add([
      ..._box('ftyp', 'isom'.codeUnits),
      ..._moov([(1, 90000)]),
    ]);
    expect(c.received, Duration.zero);
    // A fragment of a track the moov didn't describe is ignored.
    c.add(_fragment(5, 90000 * 10));
    c.add(_fragment(5, 90000 * 20));
    expect(c.received, Duration.zero);
  });

  test('the clock gives up quietly on what is not an MP4', () {
    final c = Mp4Clock();
    c.add([0, 0, 0, 3, 1, 2, 3, 4, 5, 6, 7, 8]);
    c.add(_fragment(1, 90000));
    expect(c.received, Duration.zero);
  });

  testWidgets('the export dialog shows how far it has got and can stop', (
    tester,
  ) async {
    final progress = ValueNotifier<ExportProgress>(const (0, Duration.zero));
    var cancelled = 0;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: ExportProgressDialog(
            length: const Duration(minutes: 30),
            progress: progress,
            onCancel: () => cancelled++,
          ),
        ),
      ),
    );
    expect(find.text('Starting… 0.0 MB saved'), findsOneWidget);
    expect(
      tester
          .widget<LinearProgressIndicator>(find.byType(LinearProgressIndicator))
          .value,
      isNull,
    );

    progress.value = (3 * 1048576, const Duration(minutes: 12));
    await tester.pump();
    expect(find.text('12 min of 30 min (40%). 3.0 MB saved'), findsOneWidget);
    expect(
      tester
          .widget<LinearProgressIndicator>(find.byType(LinearProgressIndicator))
          .value,
      closeTo(0.4, 0.001),
    );

    await tester.tap(find.text('Cancel'));
    await tester.pump();
    expect(cancelled, 1);
    expect(find.text('Cancelling…'), findsOneWidget);
    // Asked once; a second tap does nothing.
    await tester.tap(find.text('Cancel'));
    await tester.pump();
    expect(cancelled, 1);
    progress.dispose();
  });

  testWidgets('back does not close the export dialog', (tester) async {
    final progress = ValueNotifier<ExportProgress>(const (0, Duration.zero));
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showDialog<void>(
              context: context,
              builder: (_) => ExportProgressDialog(
                length: const Duration(minutes: 1),
                progress: progress,
                onCancel: () {},
              ),
            ),
            child: const Text('Export'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('Export'));
    // The bar keeps moving, so wait a while instead of settling.
    await tester.pump(const Duration(milliseconds: 500));
    final nav = tester.state<NavigatorState>(find.byType(Navigator));
    await nav.maybePop();
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.byType(ExportProgressDialog), findsOneWidget);
    progress.dispose();
  });
}
