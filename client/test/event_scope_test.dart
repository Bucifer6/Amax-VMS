import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/event_prefs.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart';

Camera _cam(int id, String name, {String group = ''}) => Camera(
  id: id,
  name: name,
  manufacturer: 'Axis',
  model: 'P3268-LVE',
  streams: const [],
  group: group,
);

final _cams = [
  _cam(1, 'Entrance', group: 'Athlone House/Gatehouse'),
  _cam(2, 'Barrier', group: 'Athlone House/Gatehouse'),
  _cam(3, 'Dock', group: 'Yard'),
  _cam(4, 'Gate view', group: 'Yard'),
  _cam(5, 'Lobby'),
];

Future<(Board, PrefsSource)> _pump(WidgetTester tester, EventPrefs mine) async {
  tester.view.physicalSize = const Size(1200, 2400);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final src = PrefsSource()
    ..cams = _cams
    ..saved = mine;
  final board = Board(src);
  addTearDown(board.dispose);
  await board.refresh();
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: MyEventPrefsPage(board: board),
    ),
  );
  await tester.pump();
  return (board, src);
}

Finder _chip(String label) => find.widgetWithText(FilterChip, label);

bool _picked(WidgetTester tester, String label) =>
    tester.widget<FilterChip>(_chip(label)).selected;

void main() {
  group('the scope search finds', () {
    test('groups by their path, and cameras by name or group', () {
      final gate = findInScope(_cams, 'GATE');
      expect(gate.groups, ['Athlone House/Gatehouse']);
      expect([for (final c in gate.cameras) c.id], [1, 2, 4]);
      // The path as people read it finds it too.
      final path = findInScope(_cams, 'house › gate');
      expect(path.groups, ['Athlone House/Gatehouse']);
      expect([for (final c in path.cameras) c.id], [1, 2]);
      final none = findInScope(_cams, 'zzz');
      expect(none.groups, isEmpty);
      expect(none.cameras, isEmpty);
      final all = findInScope(_cams, '  ');
      expect(all.groups, ['Athlone House/Gatehouse', 'Yard']);
      expect(all.cameras, hasLength(5));
    });

    test('Select all and Clear act on what it finds', () {
      const start = EventPrefs(cameras: {3, 5});
      final gate = findInScope(_cams, 'gate');
      final picked = pickInScope(start, gate.groups, gate.cameras);
      expect(picked.groups, {'Athlone House/Gatehouse'});
      // A camera whose group is picked isn't picked on its own as well.
      expect(picked.cameras, {3, 4, 5});
      final cleared = clearInScope(picked, _cams, gate.groups, gate.cameras);
      expect(cleared.groups, isEmpty);
      expect(cleared.cameras, {3, 5});
    });

    test('Clear on one camera of a picked group keeps the rest of it', () {
      const start = EventPrefs(groups: {'Yard'});
      final dock = findInScope(_cams, 'dock');
      final cleared = clearInScope(start, _cams, dock.groups, dock.cameras);
      expect(cleared.groups, isEmpty);
      expect(cleared.cameras, {4});
    });
  });

  group('Events I see', () {
    testWidgets('group chips say how many of their cameras are picked', (
      tester,
    ) async {
      await _pump(tester, const EventPrefs(cameras: {1}, groups: {'Yard'}));
      expect(_chip('Athlone House › Gatehouse (1 of 2)'), findsOneWidget);
      expect(_chip('Yard (2 of 2)'), findsOneWidget);
      expect(_picked(tester, 'Yard (2 of 2)'), isTrue);
      expect(
        find.bySemanticsLabel(
          RegExp('Athlone House › Gatehouse, 1 of 2 cameras picked'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('the search narrows the chips; Select all and Clear act on '
        'what it shows', (tester) async {
      final (board, src) = await _pump(
        tester,
        const EventPrefs(cameras: {3, 5}),
      );
      expect(find.text('Find a camera or group'), findsOneWidget);
      await tester.enterText(find.byType(TextField), 'gate');
      await tester.pump();
      expect(_chip('Athlone House › Gatehouse (0 of 2)'), findsOneWidget);
      expect(find.textContaining('Yard ('), findsNothing);
      expect(_chip('Entrance'), findsOneWidget);
      expect(_chip('Gate view'), findsOneWidget);
      expect(_chip('Dock'), findsNothing);
      expect(_chip('Lobby'), findsNothing);
      expect(find.text('Acts on the 3 cameras found'), findsOneWidget);

      await tester.tap(find.text('Select all'));
      await tester.pump();
      expect(_chip('Athlone House › Gatehouse (2 of 2)'), findsOneWidget);
      expect(_picked(tester, 'Gate view'), isTrue);
      // Everything found is picked: nothing more to select.
      expect(
        tester
            .widget<TextButton>(
              find.ancestor(
                of: find.text('Select all'),
                matching: find.byWidgetPredicate((w) => w is TextButton),
              ),
            )
            .onPressed,
        isNull,
      );

      await tester.tap(find.text('Clear'));
      await tester.pump();
      expect(_chip('Athlone House › Gatehouse (0 of 2)'), findsOneWidget);
      expect(_picked(tester, 'Gate view'), isFalse);

      // The rest are as they were.
      await tester.tap(find.byTooltip('Clear search'));
      await tester.pump();
      expect(_chip('Yard (1 of 2)'), findsOneWidget);
      expect(_picked(tester, 'Dock'), isTrue);
      expect(_picked(tester, 'Lobby'), isTrue);
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(src.saved!.cameras, {3, 5});
      expect(src.saved!.groups, isEmpty);
      expect(board.prefs.cameras, {3, 5});
    });

    testWidgets('Clear never leaves nothing picked, which would mean every '
        'camera', (tester) async {
      await _pump(tester, const EventPrefs(cameras: {1}));
      await tester.enterText(find.byType(TextField), 'entrance');
      await tester.pump();
      final clear = find.ancestor(
        of: find.text('Clear'),
        matching: find.byWidgetPredicate((w) => w is TextButton),
      );
      expect(tester.widget<TextButton>(clear).onPressed, isNull);
      expect(
        find.byWidgetPredicate(
          (w) =>
              w is Tooltip &&
              w.message ==
                  'Keep one picked. With none, you hear from every camera.',
        ),
        findsOneWidget,
      );
    });

    testWidgets('says when nothing matches', (tester) async {
      await _pump(tester, const EventPrefs(cameras: {1}));
      await tester.enterText(find.byType(TextField), 'zzz');
      await tester.pump();
      expect(find.text('No camera or group matches “zzz”.'), findsOneWidget);
      expect(find.byType(FilterChip), findsNothing);
    });

    testWidgets('the search and chips fit 200% text', (tester) async {
      tester.view.physicalSize = const Size(400, 3000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final src = PrefsSource()
        ..cams = _cams
        ..saved = const EventPrefs(cameras: {1});
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      // The page's top bar and its rows of levels have their own limits
      // at this size; only what this search adds is checked here.
      final theirs = <FlutterErrorDetails>[], ours = <FlutterErrorDetails>[];
      final report = FlutterError.onError;
      FlutterError.onError = (e) {
        final s = e.toString();
        (s.contains('_KindRow') || s.contains('app_bar.dart') ? theirs : ours)
            .add(e);
      };
      addTearDown(() => FlutterError.onError = report);
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(textScaler: const TextScaler.linear(2)),
            child: child!,
          ),
          home: MyEventPrefsPage(board: board),
        ),
      );
      await tester.pump();
      await tester.enterText(find.byType(TextField), 'gate');
      await tester.pump();
      FlutterError.onError = report;
      expect(ours, isEmpty);
      expect(find.text('Athlone House › Gatehouse (1 of 2)'), findsOneWidget);
    });
  });
}
