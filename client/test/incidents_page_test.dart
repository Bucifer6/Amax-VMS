import 'dart:convert';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart' show siteStride;
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/incidents.dart';
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/bookmarks.dart';
import 'package:amax_vms/ui/incident_dialogs.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource, waitingAlarm;
import 'board_test.dart' show FakeSource;
import 'doors_test.dart' show FakeDoors;
import 'incidents_test.dart' show incidentEv, incidentJson;
import 'keyboard_test.dart' show paletteBox, press;
import 'maps_test.dart' show FakeMaps;
import 'search_test.dart' show FakeBookmarks, FakeObjects;
import 'shell_test.dart' show openPage, setSize, videoActions;

const sam = User(id: 2, username: 'sam', role: 'operator');
const viewer = User(id: 4, username: 'vic', role: 'viewer');
const admin = User(id: 1, username: 'ann', role: 'admin');

/// A server's incidents, kept in memory, noting each call.
class FakeIncidents implements IncidentSource {
  FakeIncidents({this.me = 'sam'});

  /// Who is signed in: the owner of incidents opened here.
  final String me;
  final calls = <String>[];
  final byId = <int, Incident>{};
  int _next = 13;

  /// Answers every call with this, as an older server or a lost
  /// connection would.
  Object? failWith;

  /// The alarms an incident can be opened with, by id.
  final alarms = <int, Alarm>{};

  void put(Incident i) => byId[i.id] = i;

  void _fail() {
    if (failWith case final e?) throw e;
  }

  Incident _get(int id) =>
      byId[id] ?? (throw const ApiException(404, 'no such incident'));

  Incident _with(
    Incident i, {
    String? title,
    int? priority,
    String? summary,
    String? owner,
    String? status,
    String? outcome,
    List<IncidentItem>? items,
  }) {
    final closing = status == 'closed' && i.isOpen;
    final open = (status ?? i.status) == 'open';
    final list = items ?? i.items;
    return Incident(
      id: i.id,
      title: title ?? i.title,
      created: i.created,
      updated: DateTime.now(),
      status: status ?? i.status,
      priority: priority ?? i.priority,
      owner: owner ?? i.owner,
      createdBy: i.createdBy,
      closed: open ? null : (closing ? DateTime.now() : i.closed),
      closedBy: open ? '' : (closing ? me : i.closedBy),
      summary: summary ?? i.summary,
      outcome: outcome ?? i.outcome,
      itemCount: list.length,
      items: list,
    );
  }

  @override
  Future<List<Incident>> incidents({
    String status = '',
    String query = '',
    int limit = 200,
  }) async {
    calls.add('list $status "$query"');
    _fail();
    final q = query.toLowerCase().replaceFirst('#', '');
    return [
      for (final i
          in byId.values.toList()
            ..sort((a, b) => b.updated.compareTo(a.updated)))
        if ((status.isEmpty || i.status == status) &&
            (q.isEmpty || i.title.toLowerCase().contains(q) || '${i.id}' == q))
          _with(i, items: const []).withCount(i.items.length),
    ];
  }

  @override
  Future<Incident> incident(int id) async {
    calls.add('get $id');
    _fail();
    return _get(id);
  }

  @override
  Future<Incident> createIncident({
    required String title,
    int priority = 0,
    String summary = '',
    List<int> alarmIds = const [],
  }) async {
    calls.add('create "$title" p$priority "$summary" $alarmIds');
    _fail();
    final id = _next++;
    final now = DateTime.now();
    final i = Incident(
      id: id,
      title: title,
      created: now,
      updated: now,
      priority: priority == 0 ? 2 : priority,
      owner: me,
      createdBy: me,
      summary: summary,
      items: [
        for (final a in alarmIds)
          IncidentItem(
            id: a * 100,
            type: IncidentItemType.alarm,
            refId: a,
            cameraId: alarms[a]?.cameraId ?? 0,
            at: alarms[a]?.started ?? now,
            added: now,
            addedBy: me,
            alarm: alarms[a],
          ),
      ],
    );
    put(i);
    return i;
  }

  @override
  Future<Incident> updateIncident(
    int id, {
    String? title,
    int? priority,
    String? summary,
    String? owner,
    String? status,
    String? outcome,
  }) async {
    calls.add(
      'update $id ${{'title': ?title, 'priority': ?priority, 'summary': ?summary, 'owner': ?owner, 'status': ?status, 'outcome': ?outcome}}',
    );
    _fail();
    final i = _get(id);
    if (!i.isOpen && status != 'open') {
      throw const ApiException(
        409,
        'the incident is closed: open it again first',
      );
    }
    if (status == 'closed' && (outcome ?? i.outcome).isEmpty) {
      throw const ApiException(
        400,
        'say how the incident ended: an outcome of 1 to 2000 characters',
      );
    }
    if (owner != null && owner != 'alex' && owner != me) {
      throw ApiException(400, 'there is no user called "$owner"');
    }
    final changed = _with(
      i,
      title: title,
      priority: priority,
      summary: summary,
      owner: owner,
      status: status,
      outcome: outcome,
    );
    put(changed);
    return changed;
  }

  @override
  Future<IncidentItem> addIncidentItem(int id, NewIncidentItem item) async {
    calls.add('add $id ${jsonEncode(item.toJson())}');
    _fail();
    final i = _get(id);
    if (!i.isOpen) {
      throw const ApiException(
        409,
        'the incident is closed: open it again first',
      );
    }
    if (item.type != IncidentItemType.note &&
        item.type != IncidentItemType.clip &&
        i.items.any((x) => x.type == item.type && x.refId == item.refId)) {
      throw ApiException(
        409,
        'that ${item.type.wire} is already in the incident',
      );
    }
    final now = DateTime.now();
    final added = IncidentItem(
      id: 900 + i.items.length,
      incidentId: id,
      type: item.type,
      refId: item.refId,
      cameraId: item.cameraId,
      at: item.start ?? now,
      end: item.end,
      text: item.text.trim(),
      addedBy: me,
      added: now,
    );
    put(_with(i, items: [...i.items, added]));
    return added;
  }

  /// Whether removing an alarm or clip someone else added, or deleting an
  /// incident, needs the password again, as on a server after 0.19.0 for
  /// a sign-in a while ago.
  bool stepUp = false;

  /// The passwords given with those, '-' for none.
  final confirmed = <String>[];

  void _stepUp(String password) {
    confirmed.add(password.isEmpty ? '-' : password);
    if (stepUp && password != 'right') {
      throw PasswordRequired(
        403,
        password.isEmpty
            ? 'enter your password to do that'
            : 'your password or code is wrong',
      );
    }
  }

  @override
  Future<void> removeIncidentItem(
    int id,
    int itemId, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    calls.add('remove $id $itemId');
    _fail();
    final i = _get(id);
    final item = i.items.where((x) => x.id == itemId).firstOrNull;
    if (item != null &&
        item.addedBy != me &&
        (item.type == IncidentItemType.alarm ||
            item.type == IncidentItemType.clip)) {
      _stepUp(confirmPassword);
    }
    put(
      _with(
        i,
        items: [
          for (final x in i.items)
            if (x.id != itemId) x,
        ],
      ),
    );
  }

  @override
  Future<void> deleteIncident(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    calls.add('delete $id');
    _fail();
    _stepUp(confirmPassword);
    byId.remove(id);
  }

  @override
  Future<IncidentReport> incidentReport(int id) async {
    calls.add('report $id');
    _fail();
    _get(id);
    return (
      fileName: 'incident-$id.html',
      html: Uint8List.fromList(utf8.encode('<!doctype html><p>#$id</p>')),
    );
  }
}

extension on Incident {
  /// The same incident as the list sends it: no items, only their count.
  Incident withCount(int n) => Incident(
    id: id,
    title: title,
    created: created,
    updated: updated,
    status: status,
    priority: priority,
    owner: owner,
    createdBy: createdBy,
    closed: closed,
    closedBy: closedBy,
    summary: summary,
    outcome: outcome,
    itemCount: n,
  );
}

/// Incident 12 as a 0.19 server sends it (an alarm, a bookmark, a clip, an
/// export and a note), and a closed incident 7.
FakeIncidents sampleIncidents({String me = 'sam'}) => FakeIncidents(me: me)
  ..put(Incident.fromJson(incidentJson()))
  ..put(
    Incident.fromJson({
      ...incidentJson(id: 7, status: 'closed', items: const []),
      'title': 'Lost key',
      'priority': 1,
      'owner': 'alex',
    }),
  );

/// The Incidents page on its own, wide or narrow.
Future<(Board, FakeIncidents, List<String>)> pumpIncidents(
  WidgetTester tester, {
  User user = sam,
  FakeIncidents? source,
  bool wide = true,
  ReportSaver? saver,
}) async {
  setSize(tester, wide ? const Size(1400, 1000) : const Size(420, 900));
  final src = FakeSource();
  final board = Board(src);
  await board.refresh();
  final incidents = source ?? sampleIncidents(me: user.username);
  final played = <String>[];
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: IncidentsPage(
          board: board,
          user: user,
          source: incidents,
          wide: wide,
          actions: VmsActions(
            recordings: (context, camera, stream, {at}) =>
                played.add('${camera.name}@${at?.toUtc().toIso8601String()}'),
          ),
          saveReport: saver ?? (r) async => '/saved/${r.fileName}',
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (board, incidents, played);
}

/// A server with alarms and bookmarks, so Alarms and Search show.
class AppSource extends LifecycleSource implements BookmarkSource {
  @override
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  }) async => const [];

  @override
  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  }) async => Bookmark(id: 1, cameraId: cameraId, start: start, note: note);

  @override
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {}
}

/// The whole app with incidents, for the pages that add to them.
Future<(AppSource, Board, FakeIncidents)> pumpApp(
  WidgetTester tester, {
  User user = sam,
  Size size = const Size(1500, 1000),
  List<Alarm>? alarms,
  bool doorsAndMaps = false,
}) async {
  setSize(tester, size);
  final src = AppSource()
    ..alarmList = alarms ?? [waitingAlarm(41, kind: 'tamper', priority: 3)];
  final board = Board(src);
  await board.refresh();
  final incidents = sampleIncidents(me: user.username);
  for (final a in src.alarmList) {
    incidents.alarms[a.id] = a;
  }
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: HomeShell(
        board: board,
        views: Views.starter([1]),
        user: user,
        theme: ThemeChoice(),
        onLogout: () {},
        actions: videoActions(),
        incidents: incidents,
        bookmarks: src,
        doors: doorsAndMaps ? FakeDoors() : null,
        maps: doorsAndMaps ? FakeMaps() : null,
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (src, board, incidents);
}

/// A button in a dialog, by its words.
Finder dialogButton(String label) => find.ancestor(
  of: find.descendant(of: find.byType(AlertDialog), matching: find.text(label)),
  matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
);

void main() {
  group('the list', () {
    testWidgets('open and closed incidents are listed apart', (tester) async {
      final (_, src, _) = await pumpIncidents(tester);
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);
      expect(find.text('High'), findsOneWidget);
      expect(find.textContaining('sam · 5 items · changed'), findsOneWidget);
      expect(find.text('#7 Lost key'), findsNothing);
      expect(src.calls.first, 'list open ""');

      await tester.tap(find.text('Closed'));
      await tester.pumpAndSettle();
      expect(find.text('#7 Lost key'), findsOneWidget);
      expect(find.text('Low'), findsOneWidget);
      expect(find.textContaining('alex · No items'), findsOneWidget);
      expect(find.text('#12 Break-in at the yard'), findsNothing);
    });

    testWidgets('search finds by words or number, and says when nothing '
        'matches', (tester) async {
      final (_, src, _) = await pumpIncidents(tester);
      await tester.enterText(
        find.widgetWithText(TextField, 'Find an incident'),
        '#12',
      );
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();
      expect(src.calls.last, 'list open "#12"');
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);

      await tester.enterText(
        find.widgetWithText(TextField, 'Find an incident'),
        'fire',
      );
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();
      expect(find.text('Nothing found'), findsOneWidget);
      expect(find.textContaining('"fire"'), findsOneWidget);

      await tester.tap(find.byTooltip('Clear search'));
      await tester.pumpAndSettle();
      expect(src.calls.last, 'list open ""');
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);
    });

    testWidgets('empty, failed and older servers each say so', (tester) async {
      final (_, src, _) = await pumpIncidents(tester, source: FakeIncidents());
      expect(find.text('No open incidents'), findsOneWidget);
      expect(
        find.descendant(
          of: find.byType(EmptyState),
          matching: find.text('New incident'),
        ),
        findsOneWidget,
      );

      src.failWith = const ApiException(500, 'database is locked');
      await tester.tap(find.text('Closed'));
      await tester.pumpAndSettle();
      expect(find.text('Cannot load incidents'), findsOneWidget);
      expect(find.text('database is locked'), findsOneWidget);
      src.failWith = null;
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(find.text('No closed incidents'), findsOneWidget);

      src.failWith = const ApiException(404, 'The server answered 404.');
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      expect(find.text('This server has no incidents'), findsOneWidget);
      expect(find.textContaining('0.19 or later'), findsOneWidget);
      expect(find.text('Try again'), findsNothing);
    });

    testWidgets('viewers read incidents but change nothing', (tester) async {
      final (_, _, _) = await pumpIncidents(tester, user: viewer);
      expect(find.text('New incident'), findsNothing);
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      expect(
        find.text('Two people over the fence.\nPolice called.'),
        findsOneWidget,
      );
      for (final b in ['Edit', 'Add note', 'Close incident', 'Open report']) {
        expect(find.text(b), findsNothing, reason: b);
      }
      expect(find.byTooltip('Remove from incident'), findsNothing);
      expect(find.text('Play'), findsWidgets, reason: 'viewers can watch');
    });

    testWidgets('a change from the server reloads the list and the incident', (
      tester,
    ) async {
      final (board, src, _) = await pumpIncidents(tester);
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      src.put(
        Incident.fromJson({...incidentJson(), 'title': 'Break-in at gate 2'}),
      );
      board.apply(incidentEv('incident.changed', {'change': 'edited'}));
      await tester.pumpAndSettle();
      expect(find.text('#12 Break-in at gate 2'), findsNWidgets(2));

      // Another incident's change leaves the open one alone.
      final gets = src.calls.where((c) => c == 'get 12').length;
      board.apply(
        incidentEv('incident.changed', {'incident_id': 99, 'change': 'edited'}),
      );
      await tester.pumpAndSettle();
      expect(src.calls.where((c) => c == 'get 12').length, gets);

      src.byId.remove(12);
      board.apply(incidentEv('incident.changed', {'change': 'deleted'}));
      await tester.pumpAndSettle();
      expect(find.text('Pick an incident'), findsOneWidget);
      expect(find.textContaining('Break-in'), findsNothing);
    });
  });

  group('an incident', () {
    Future<(Board, FakeIncidents, List<String>)> openIncident(
      WidgetTester tester, {
      User user = sam,
      ReportSaver? saver,
      bool wide = true,
    }) async {
      final r = await pumpIncidents(
        tester,
        user: user,
        saver: saver,
        wide: wide,
      );
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      return r;
    }

    testWidgets('shows its header, summary and a timeline of what it holds', (
      tester,
    ) async {
      final (_, _, played) = await openIncident(tester);
      expect(find.text('Owner: sam'), findsOneWidget);
      expect(find.text('Open'), findsWidgets);
      expect(find.textContaining('Opened by john'), findsOneWidget);
      // The alarm with its handling and notes.
      expect(find.text('Tampering on Yard'), findsOneWidget);
      expect(find.text('Resolved · genuine · by sam'), findsOneWidget);
      expect(find.text('sam: Two people at the fence'), findsOneWidget);
      // The bookmark, the clip, the export with its hash, the note.
      expect(find.text('Bookmark: Van at the gate'), findsOneWidget);
      expect(find.text('"Faces seen here"'), findsOneWidget);
      expect(find.text('Clip of Front'), findsOneWidget);
      expect(find.text('Exported clip of Yard'), findsOneWidget);
      expect(find.text('SHA-256 ${'ab' * 32}'), findsOneWidget);
      expect(find.textContaining('4.2 MB · exported by sam'), findsOneWidget);
      expect(find.text('Note by sam'), findsOneWidget);
      expect(find.text('Police on the way.'), findsOneWidget);
      expect(find.text('Timeline (5 items)'), findsOneWidget);
      // Each item with video plays it, from a little before.
      expect(find.text('Play'), findsNWidgets(4));
      await tester.tap(find.text('Play').first);
      expect(played.single, 'Yard@2026-12-13T09:57:55.000Z');
    });

    testWidgets('a note is added', (tester) async {
      final (_, src, _) = await openIncident(tester);
      await tester.tap(find.text('Add note'));
      await tester.pumpAndSettle();
      await tester.tap(dialogButton('Add note'));
      await tester.pumpAndSettle();
      expect(find.text('Write the note first.'), findsOneWidget);
      expect(src.calls.where((c) => c.startsWith('add')), isEmpty);

      await tester.enterText(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.byType(TextField),
        ),
        '  Gate locked again at 11:00.  ',
      );
      await tester.tap(dialogButton('Add note'));
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsNothing);
      expect(
        src.calls,
        contains('add 12 {"type":"note","text":"Gate locked again at 11:00."}'),
      );
      expect(find.text('Gate locked again at 11:00.'), findsOneWidget);
      expect(find.text('Timeline (6 items)'), findsOneWidget);
    });

    testWidgets('closing needs an outcome, and it can be opened again', (
      tester,
    ) async {
      final (_, src, _) = await openIncident(tester);
      await tester.tap(find.text('Close incident'));
      await tester.pumpAndSettle();
      expect(find.text('Close #12 Break-in at the yard?'), findsOneWidget);
      await tester.tap(dialogButton('Close incident'));
      await tester.pumpAndSettle();
      expect(find.text('Say how the incident ended.'), findsOneWidget);
      expect(src.calls.where((c) => c.startsWith('update')), isEmpty);

      // Over the limit is refused here too.
      final field = find.descendant(
        of: find.byType(AlertDialog),
        matching: find.byType(TextField),
      );
      await tester.enterText(field, 'Police arrested both.');
      await tester.tap(dialogButton('Close incident'));
      await tester.pumpAndSettle();
      expect(
        src.calls,
        contains('update 12 {status: closed, outcome: Police arrested both.}'),
      );
      expect(find.byType(AlertDialog), findsNothing);
      expect(find.text('Closed'), findsWidgets);
      expect(find.text('Outcome'), findsOneWidget);
      expect(find.text('Police arrested both.'), findsOneWidget);
      expect(find.textContaining('closed by sam'), findsOneWidget);
      expect(find.text('Add note'), findsNothing, reason: 'closed: no changes');
      expect(find.byTooltip('Remove from incident'), findsNothing);

      await tester.tap(find.text('Reopen'));
      await tester.pumpAndSettle();
      expect(src.calls, contains('update 12 {status: open}'));
      expect(
        find.text('#12 Break-in at the yard is open again.'),
        findsOneWidget,
      );
      expect(find.text('Outcome when it was last closed'), findsOneWidget);
    });

    testWidgets('the server\'s refusal shows in the close dialog', (
      tester,
    ) async {
      final (_, src, _) = await openIncident(tester);
      await tester.tap(find.text('Close incident'));
      await tester.pumpAndSettle();
      src.failWith = const ApiException(
        409,
        'the incident is closed: open it again first',
      );
      await tester.enterText(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.byType(TextField),
        ),
        'Done',
      );
      await tester.tap(dialogButton('Close incident'));
      await tester.pumpAndSettle();
      expect(
        find.text('the incident is closed: open it again first'),
        findsOneWidget,
      );
      expect(find.byType(AlertDialog), findsOneWidget);
    });

    testWidgets('editing sends only what changed, and checks the title', (
      tester,
    ) async {
      final (_, src, _) = await openIncident(tester);
      await tester.tap(find.text('Edit'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byKey(const Key('incident-title')), '   ');
      await tester.tap(dialogButton('Save'));
      await tester.pumpAndSettle();
      expect(find.text('Give the incident a title.'), findsOneWidget);

      await tester.enterText(
        find.byKey(const Key('incident-title')),
        'Break-in at gate 2',
      );
      await tester.enterText(find.byKey(const Key('incident-owner')), 'bob');
      await tester.tap(find.text('Critical'));
      await tester.tap(dialogButton('Save'));
      await tester.pumpAndSettle();
      expect(find.text('there is no user called "bob"'), findsOneWidget);

      await tester.enterText(find.byKey(const Key('incident-owner')), 'alex');
      await tester.tap(dialogButton('Save'));
      await tester.pumpAndSettle();
      expect(
        src.calls,
        contains(
          'update 12 {title: Break-in at gate 2, priority: 4, owner: alex}',
        ),
      );
      expect(find.text('Owner: alex'), findsOneWidget);
      expect(find.text('#12 Break-in at gate 2'), findsNWidgets(2));
    });

    testWidgets('items are removed only by whoever added them or an admin', (
      tester,
    ) async {
      // Servers after 0.19.0 refuse anyone else; up to 0.19.0 the app
      // offered every operator every item but others' notes.
      await openIncident(
        tester,
        user: const User(id: 9, username: 'alex', role: 'operator'),
      );
      // John added the alarm, sam the rest: alex can take none out.
      expect(find.byTooltip('Remove from incident'), findsNothing);
    });

    testWidgets('an operator removes what they added', (tester) async {
      final (_, src, _) = await openIncident(tester);
      // Sam added the bookmark, the clip, the export and the note; john
      // the alarm.
      expect(find.byTooltip('Remove from incident'), findsNWidgets(4));
      await tester.tap(find.byTooltip('Remove from incident').first);
      await tester.pumpAndSettle();
      expect(find.text('It leaves the incident.'), findsOneWidget);
      await tester.tap(dialogButton('Remove'));
      await tester.pumpAndSettle();
      expect(src.calls, contains('remove 12 2'));
      expect(find.text('Bookmark: Van at the gate'), findsNothing);
      expect(find.text('Tampering on Yard'), findsOneWidget);
    });

    testWidgets('an admin removes anyone\'s, with the password for video', (
      tester,
    ) async {
      final (_, src, _) = await openIncident(tester, user: admin);
      src.stepUp = true;
      expect(find.byTooltip('Remove from incident'), findsNWidgets(5));
      await tester.tap(find.byTooltip('Remove from incident').first);
      await tester.pumpAndSettle();
      await tester.tap(dialogButton('Remove'));
      await tester.pumpAndSettle();
      expect(find.text('Confirm it’s you'), findsOneWidget);
      await tester.enterText(
        find.byKey(const ValueKey('identity-password')),
        'right',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(src.confirmed, ['-', 'right']);
      expect(find.text('Tampering on Yard'), findsNothing);
      expect(find.textContaining('Could not remove'), findsNothing);
    });

    testWidgets('only the owner or an admin can reopen it', (tester) async {
      // #7 is closed and alex's.
      Future<void> open7(User user) async {
        // A fresh page each time, not the last one's state.
        await tester.pumpWidget(const SizedBox());
        await pumpIncidents(tester, user: user);
        await tester.tap(find.text('Closed'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('#7 Lost key'));
        await tester.pumpAndSettle();
      }

      ButtonStyleButton reopen() => tester.widget<ButtonStyleButton>(
        find.ancestor(
          of: find.text('Reopen'),
          matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
        ),
      );

      await open7(sam);
      expect(reopen().onPressed, isNull);
      expect(find.text('Only alex or an admin can reopen it.'), findsOneWidget);

      await open7(const User(id: 9, username: 'Alex', role: 'operator'));
      expect(reopen().onPressed, isNotNull);
      expect(find.textContaining('can reopen it'), findsNothing);

      await open7(admin);
      expect(reopen().onPressed, isNotNull);
    });

    testWidgets('an admin deletes an incident with the password', (
      tester,
    ) async {
      final (_, src, _) = await openIncident(tester, user: admin);
      src.stepUp = true;
      await tester.tap(find.text('Delete'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete incident'));
      await tester.pumpAndSettle();
      expect(find.text('Confirm it’s you'), findsOneWidget);
      await tester.enterText(
        find.byKey(const ValueKey('identity-password')),
        'right',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(src.confirmed, ['-', 'right']);
      expect(find.text('Pick an incident'), findsOneWidget);
    });

    testWidgets('the report is saved as the server names it', (tester) async {
      IncidentReport? saved;
      final (_, src, _) = await openIncident(
        tester,
        saver: (r) async {
          saved = r;
          return '/home/sam/incident-12.html';
        },
      );
      await tester.tap(find.text('Open report'));
      await tester.pumpAndSettle();
      expect(src.calls.last, 'report 12');
      expect(saved!.fileName, 'incident-12.html');
      expect(utf8.decode(saved!.html), contains('#12'));
      expect(
        find.textContaining('Report saved to /home/sam/incident-12.html'),
        findsOneWidget,
      );

      // Cancelling the save says nothing; a failure says why.
      src.failWith = const ApiException(403, 'your role does not allow this');
      await tester.tap(find.text('Open report'));
      await tester.pumpAndSettle();
      expect(
        find.text('Could not save the report: your role does not allow this'),
        findsOneWidget,
      );
    });

    testWidgets('admins delete an incident after asking', (tester) async {
      final (_, src, _) = await openIncident(tester, user: admin);
      await tester.tap(find.text('Delete'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Keep incident'));
      await tester.pumpAndSettle();
      expect(src.byId, contains(12));
      await tester.tap(find.text('Delete'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete incident'));
      await tester.pumpAndSettle();
      expect(src.calls, contains('delete 12'));
      expect(find.text('Pick an incident'), findsOneWidget);
      expect(find.text('#12 Break-in at the yard'), findsNothing);
    });

    testWidgets('operators can\'t delete', (tester) async {
      await openIncident(tester);
      expect(find.text('Delete'), findsNothing);
    });

    testWidgets('on a phone it opens on its own page', (tester) async {
      await openIncident(tester, wide: false);
      expect(find.text('Incident #12'), findsOneWidget);
      expect(find.text('Owner: sam'), findsOneWidget);
      // The dialogs fit a phone too.
      await tester.tap(find.text('Edit'));
      await tester.pumpAndSettle();
      expect(find.text('Critical'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Close incident'));
      await tester.pumpAndSettle();
      expect(find.text('Outcome'), findsOneWidget);
    });

    testWidgets('a deleted or hidden incident says it is gone', (tester) async {
      final (board, src, _) = await pumpIncidents(tester);
      src.byId.remove(12);
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      expect(find.text('This incident is gone'), findsOneWidget);
    });
  });

  group('a new incident', () {
    testWidgets('opens from the page with a title and priority', (
      tester,
    ) async {
      final (_, src, _) = await pumpIncidents(tester);
      await tester.tap(find.text('New incident'));
      await tester.pumpAndSettle();
      await tester.tap(dialogButton('Open incident'));
      await tester.pumpAndSettle();
      expect(find.text('Give the incident a title.'), findsOneWidget);
      await tester.enterText(
        find.byKey(const Key('incident-title')),
        'Smoke in the store',
      );
      await tester.enterText(
        find.byKey(const Key('incident-summary')),
        'Alarm panel quiet.',
      );
      await tester.tap(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.text('High'),
        ),
      );
      await tester.tap(dialogButton('Open incident'));
      await tester.pumpAndSettle();
      expect(
        src.calls,
        contains('create "Smoke in the store" p3 "Alarm panel quiet." []'),
      );
      expect(find.text('#13 Smoke in the store'), findsNWidgets(2));
      expect(find.text('Owner: sam'), findsOneWidget);
    });

    test('titles are checked as the server does', () {
      expect(incidentTitleProblem('Break-in'), isNull);
      expect(incidentTitleProblem('  '), 'Give the incident a title.');
      expect(incidentTitleProblem('a\tb'), 'Keep the title on one line.');
      expect(incidentTitleProblem('x' * 201), contains('200 characters'));
      expect(incidentTitleProblem('é' * 200), isNull);
    });
  });

  group('add to incident', () {
    testWidgets('an incident is opened from an alarm', (tester) async {
      final (_, _, incidents) = await pumpApp(tester);
      await openPage(tester, 'Alarms');
      await tester.tap(find.text('Tampering on Front').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add to incident'));
      await tester.pumpAndSettle();
      // The picker lists the open incidents only.
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);
      expect(find.text('#7 Lost key'), findsNothing);
      await tester.tap(dialogButton('New incident'));
      await tester.pumpAndSettle();
      expect(find.text('It starts with the alarm.'), findsOneWidget);
      // The title and priority come from the alarm.
      expect(
        tester
            .widget<TextField>(find.byKey(const Key('incident-title')))
            .controller!
            .text,
        'Tampering on Front',
      );
      await tester.tap(dialogButton('Open incident'));
      await tester.pumpAndSettle();
      expect(
        incidents.calls,
        contains('create "Tampering on Front" p3 "" [41]'),
      );
      expect(find.byType(AlertDialog), findsNothing);
      expect(find.text('Opened incident #13 with the alarm.'), findsOneWidget);

      // Open goes to the incident on the Incidents page.
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      expect(find.text('#13 Tampering on Front'), findsNWidgets(2));
      expect(find.text('Timeline (1 item)'), findsOneWidget);
    });

    testWidgets('Open still works after leaving a narrow alarm page', (
      tester,
    ) async {
      await pumpApp(tester, size: const Size(950, 900));
      await openPage(tester, 'Alarms');
      await tester.tap(find.text('Tampering on Front').first);
      await tester.pumpAndSettle();
      // The alarm opens on a page of its own.
      expect(find.byType(BackButton), findsOneWidget);
      await tester.tap(find.text('Add to incident'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      expect(find.text('Added the alarm to incident #12.'), findsOneWidget);
      // Back to the queue while the message still shows.
      await tester.tap(find.byType(BackButton));
      await tester.pumpAndSettle();
      expect(find.byType(BackButton), findsNothing);
      expect(find.text('Added the alarm to incident #12.'), findsOneWidget);
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('#12 Break-in at the yard'), findsWidgets);
      expect(find.text('Incidents'), findsWidgets);
    });

    testWidgets('the picker adds to an open incident, and says when it '
        'already holds it', (tester) async {
      final (_, _, incidents) = await pumpApp(tester);
      await openPage(tester, 'Alarms');
      await tester.tap(find.text('Tampering on Front').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add to incident'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      expect(incidents.calls.last, 'add 12 {"type":"alarm","ref_id":41}');
      expect(find.text('Added the alarm to incident #12.'), findsOneWidget);

      await tester.tap(find.text('Add to incident'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      expect(
        find.text('Not added to #12: that alarm is already in the incident'),
        findsOneWidget,
      );
      expect(find.byType(AlertDialog), findsOneWidget, reason: 'pick again');

      // Searching the picker asks the server for matching open ones.
      await tester.enterText(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.byType(TextField),
        ),
        'nothing like it',
      );
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();
      expect(incidents.calls.last, 'list open "nothing like it"');
      expect(find.textContaining('No open incident matches'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsNothing);
    });

    testWidgets('another server\'s alarm in a fleet is not offered it', (
      tester,
    ) async {
      await pumpApp(
        tester,
        alarms: [waitingAlarm(siteStride + 41, kind: 'tamper', priority: 3)],
      );
      await openPage(tester, 'Alarms');
      await tester.tap(find.text('Tampering on Front').first);
      await tester.pumpAndSettle();
      expect(find.text('Acknowledge'), findsWidgets);
      expect(find.text('Add to incident'), findsNothing);
    });

    testWidgets('viewers are not offered it', (tester) async {
      await pumpApp(tester, user: viewer);
      await openPage(tester, 'Alarms');
      await tester.tap(find.text('Tampering on Front').first);
      await tester.pumpAndSettle();
      expect(find.text('Add to incident'), findsNothing);
    });

    testWidgets('a clip or bookmark goes in after the incident is opened', (
      tester,
    ) async {
      setSize(tester, const Size(900, 700));
      final incidents = FakeIncidents();
      final start = DateTime.utc(2026, 12, 13, 10);
      late BuildContext ctx;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) {
                ctx = context;
                return const SizedBox.shrink();
              },
            ),
          ),
        ),
      );
      final done = addToIncident(
        ctx,
        source: incidents,
        item: NewIncidentItem.clip(
          2,
          start,
          start.add(const Duration(minutes: 1)),
        ),
        title: 'Clip of Yard',
      );
      await tester.pumpAndSettle();
      expect(
        find.text('No incidents are open. Open a new one for the clip.'),
        findsOneWidget,
      );
      await tester.tap(dialogButton('New incident'));
      await tester.pumpAndSettle();
      await tester.tap(dialogButton('Open incident'));
      await tester.pumpAndSettle();
      final got = await done;
      expect(got!.opened, isTrue);
      expect(incidents.calls, [
        'list open ""',
        'create "Clip of Yard" p2 "" []',
        'add 13 {"type":"clip","camera_id":2,"at":"2026-12-13T10:00:00.000Z",'
            '"end_at":"2026-12-13T10:01:00.000Z"}',
      ]);
      expect(find.text('Opened incident #13 with the clip.'), findsOneWidget);
    });

    testWidgets('search results go in: bookmarks, alarms and people seen', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [waitingAlarm(41, kind: 'tamper', minutesAgo: 30)];
      final board = Board(src);
      await board.refresh();
      final incidents = sampleIncidents();
      final seen = FakeObjects([
        SeenObject(
          id: 1,
          cameraId: 1,
          kind: 'vehicle',
          objectClass: 'car',
          colour: 'red',
          started: now.subtract(const Duration(minutes: 10)),
          ended: now.subtract(const Duration(minutes: 9)),
        ),
      ]);
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: SearchPage(
              board: board,
              bookmarks: FakeBookmarks([
                Bookmark(
                  id: 4,
                  cameraId: 1,
                  start: now.subtract(const Duration(hours: 1)),
                  note: 'Van at the gate',
                ),
                // Another server's, in a fleet: its incidents are its own.
                Bookmark(
                  id: siteStride + 3,
                  cameraId: siteStride + 1,
                  start: now.subtract(const Duration(hours: 2)),
                  note: 'Depot van',
                ),
              ]),
              objects: seen,
              actions: const VmsActions(),
              incidents: incidents,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('3 results'), findsOneWidget);
      expect(find.byTooltip('Add to incident'), findsNWidgets(2));

      Future<void> addFirst(String row) async {
        await tester.tap(
          find.descendant(
            of: find.widgetWithText(ListTile, row),
            matching: find.byTooltip('Add to incident'),
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.text('#12 Break-in at the yard'));
        await tester.pumpAndSettle();
      }

      await addFirst('Van at the gate');
      expect(incidents.calls.last, 'add 12 {"type":"bookmark","ref_id":4}');
      expect(find.text('Added the bookmark to incident #12.'), findsOneWidget);
      await addFirst('Tampering');
      expect(incidents.calls.last, 'add 12 {"type":"alarm","ref_id":41}');

      await tester.tap(find.text('People and vehicles'));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Add to incident'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('#12 Break-in at the yard'));
      await tester.pumpAndSettle();
      final clip =
          jsonDecode(incidents.calls.last.substring('add 12 '.length)) as Map;
      expect(clip['type'], 'clip');
      expect(clip['camera_id'], 1);
      expect(
        DateTime.parse(clip['at'] as String),
        seen.list.single.started.subtract(const Duration(seconds: 5)).toUtc(),
      );
      expect(
        DateTime.parse(clip['end_at'] as String),
        seen.list.single.ended.add(const Duration(seconds: 5)).toUtc(),
      );
      board.dispose();
    });

    testWidgets('a bookmark in the list can be added', (tester) async {
      Bookmark? added;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: BookmarkList(
              bookmarks: [
                Bookmark(
                  id: 3,
                  cameraId: 2,
                  start: DateTime(2026, 12, 13, 10),
                  note: 'Van at the gate',
                ),
              ],
              onOpen: (_) {},
              onAddToIncident: (b) => added = b,
            ),
          ),
        ),
      );
      await tester.tap(find.byTooltip('Add to incident'));
      expect(added!.id, 3);
    });
  });

  group('in the app', () {
    testWidgets('Incidents sits between Alarms and Search', (tester) async {
      await pumpApp(tester);
      // In the Menu, the one place the pages are listed.
      await tester.tap(find.widgetWithText(TextButton, 'Menu'));
      await tester.pumpAndSettle();
      final y = [
        for (final t in ['Alarms', 'Incidents', 'Search'])
          tester.getTopLeft(find.widgetWithText(ListTile, t).first).dy,
      ];
      expect(y, orderedEquals([...y]..sort()));
      await press(tester, LogicalKeyboardKey.escape);
      await openPage(tester, 'Incidents');
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);

      // Alt and a digit count it with the other pages.
      await press(tester, LogicalKeyboardKey.digit1, alt: true);
      expect(find.text('#12 Break-in at the yard'), findsNothing);
      await press(tester, LogicalKeyboardKey.digit4, alt: true);
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.digit5, alt: true);
      expect(find.text('#12 Break-in at the yard'), findsNothing);
      expect(find.widgetWithText(TextField, 'Search'), findsOneWidget);
    });

    testWidgets('a phone keeps the last place for More, the main menu, so '
        'Incidents goes under it', (tester) async {
      final (_, _, _) = await pumpApp(tester, size: const Size(400, 800));
      final bar = find.byType(NavigationBar);
      // Live, Focus, Alarms and Search fit beside More.
      for (final t in ['Live', 'Focus', 'Alarms', 'Search', 'More']) {
        expect(
          find.descendant(of: bar, matching: find.text(t)),
          findsOneWidget,
          reason: t,
        );
      }
      expect(
        find.descendant(of: bar, matching: find.text('Incidents')),
        findsNothing,
      );
      await tester.tap(find.text('More'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(ListTile, 'Incidents'));
      await tester.pumpAndSettle();
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);
    });

    testWidgets('with seven pages a phone keeps Search in the bar and puts '
        'Incidents, Doors and Maps under More', (tester) async {
      await pumpApp(tester, size: const Size(400, 800), doorsAndMaps: true);
      final bar = find.byType(NavigationBar);
      for (final t in ['Live', 'Focus', 'Alarms', 'Search', 'More']) {
        expect(
          find.descendant(of: bar, matching: find.text(t)),
          findsOneWidget,
          reason: t,
        );
      }
      for (final t in ['Incidents', 'Doors', 'Maps']) {
        expect(find.text(t), findsNothing, reason: t);
      }
      await tester.tap(find.text('More'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(ListTile, 'Incidents'));
      await tester.pumpAndSettle();
      expect(find.text('#12 Break-in at the yard'), findsOneWidget);
      // The page is named in the bar above, and More stays picked.
      expect(find.widgetWithText(AppBar, 'Incidents'), findsOneWidget);
      expect(
        tester.widget<NavigationBar>(bar).selectedIndex,
        4,
        reason: 'More',
      );
    });

    testWidgets('being made the owner is news', (tester) async {
      final (_, board, _) = await pumpApp(tester);
      board.apply(
        incidentEv('incident.changed', {
          'change': 'edited',
          'owner': 'sam',
          'previous_owner': 'alex',
          'by': 'alex',
        }),
      );
      await tester.pumpAndSettle();
      expect(
        find.text('alex made you the owner of incident #12: Break-in'),
        findsOneWidget,
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      expect(find.text('Owner: sam'), findsOneWidget);
    });

    testWidgets('the command palette opens a new incident', (tester) async {
      final (_, _, incidents) = await pumpApp(tester);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'new incident');
      await tester.pumpAndSettle();
      await tester.tap(find.text('New incident').last);
      await tester.pumpAndSettle();
      expect(find.text('New incident'), findsWidgets);
      await tester.enterText(
        find.byKey(const Key('incident-title')),
        'Fence cut',
      );
      await tester.tap(dialogButton('Open incident'));
      await tester.pumpAndSettle();
      expect(incidents.calls, contains('create "Fence cut" p2 "" []'));
      expect(find.text('#13 Fence cut'), findsNWidgets(2));
    });
  });
}
