import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/playback.dart';
import 'package:amax_vms/state/timeline.dart';
import 'package:amax_vms/ui/bookmarks.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

Widget _app(Widget child) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Scaffold(body: child),
);

void main() {
  final t = DateTime(2026, 12, 10, 14, 2, 10);
  final marks = [
    Bookmark(id: 2, cameraId: 1, start: t, note: 'Van at the gate', by: 'op'),
    Bookmark(
      id: 1,
      cameraId: 1,
      start: t.subtract(const Duration(hours: 1)),
      end: t.subtract(const Duration(minutes: 59)),
      note: 'Delivery',
      by: 'admin',
    ),
  ];

  test('reads a bookmark from the server', () {
    final b = Bookmark.fromJson({
      'id': 3,
      'camera_id': 7,
      'start': '2026-12-10T14:00:00Z',
      'end': '2026-12-10T14:00:30Z',
      'note': 'Gate left open',
      'by': 'op',
    });
    expect(b.cameraId, 7);
    expect(b.end!.difference(b.start), const Duration(seconds: 30));
    expect(b.by, 'op');
    expect(bookmarkWhen(b.start, b.end), endsWith('(30 s)'));
  });

  testWidgets('the note dialog needs a note and returns it', (tester) async {
    String? result = 'unset';
    await tester.pumpWidget(
      _app(
        Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<String>(
              context: context,
              builder: (_) => const BookmarkNoteDialog(when: '14:02:10'),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    final save = find.widgetWithText(FilledButton, 'Save bookmark');
    expect(tester.widget<FilledButton>(save).onPressed, isNull);
    await tester.enterText(find.byType(TextField), '  Van at the gate ');
    await tester.pump();
    await tester.tap(save);
    await tester.pumpAndSettle();
    expect(result, 'Van at the gate');
  });

  testWidgets(
    'the list is oldest first and offers removal only where allowed',
    (tester) async {
      Bookmark? opened, removed;
      await tester.pumpWidget(
        _app(
          BookmarkList(
            bookmarks: marks,
            onOpen: (b) => opened = b,
            canRemove: (b) => b.by == 'op',
            onRemove: (b) => removed = b,
          ),
        ),
      );
      final first = tester.getTopLeft(find.text('Delivery'));
      final second = tester.getTopLeft(find.text('Van at the gate'));
      expect(first.dy, lessThan(second.dy));
      expect(find.byTooltip('Remove bookmark'), findsOneWidget);
      await tester.tap(find.byTooltip('Remove bookmark'));
      expect(removed?.id, 2);
      await tester.tap(find.text('Delivery'));
      expect(opened?.id, 1);
    },
  );

  testWidgets('an empty day says so', (tester) async {
    await tester.pumpWidget(
      _app(BookmarkList(bookmarks: const [], onOpen: (_) {})),
    );
    expect(find.text('No bookmarks on this day.'), findsOneWidget);
  });

  testWidgets('the timeline counts bookmarks for screen readers', (
    tester,
  ) async {
    await tester.pumpWidget(
      _app(
        DayTimeline(
          day: t,
          spans: const [],
          bookmarks: marks,
          zoom: TimelineZoom.day,
          onPick: (_) {},
        ),
      ),
    );
    expect(find.bySemanticsLabel(RegExp('2 bookmarks')), findsOneWidget);
  });
}
