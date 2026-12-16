import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/disks.dart';
import 'package:amax_vms/api/health.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/playback.dart';
import 'package:amax_vms/screens/recording_disks.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/clock_zone.dart';
import 'package:amax_vms/state/health.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/services.dart' show LogicalKeyboardKey;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'health_test.dart'
    show FakeHealth, loadedBoard, overviewJson, problem, pumpShell;
import 'keyboard_test.dart' show paletteBox, press;
import 'settings_test.dart' show FakeAdmin, me;
import 'shell_test.dart' show setSize;

const _tb = 1000000000000;

RecordingDisk disk(
  int id, {
  String label = '',
  DiskState state = DiskState.ok,
  DiskReason reason = DiskReason.none,
  String mode = 'record',
  int streams = 0,
  int cameras = 0,
  int away = 0,
  int stopped = 0,
  int recordingsBytes = 0,
  int? total = 4 * _tb,
  int? free = 2 * _tb,
  int reserve = 50000000000,
  bool reserveSet = false,
  DateTime? offlineSince,
  DateTime? emptyBy,
  DateTime? barredUntil,
  DateTime? oldest,
  DateTime? newest,
  bool unstable = false,
  bool retired = false,
  DiskGrant? grant,
  String detail = '',
}) => RecordingDisk(
  id: id,
  label: label.isEmpty ? 'Disk $id' : label,
  path: '/mnt/video$id/amaxvms',
  mode: mode,
  state: state,
  reason: reason,
  detail: detail,
  takesRecordings: state == DiskState.ok && mode == 'record',
  total: total,
  free: free,
  reserve: reserve,
  reserveSet: reserveSet,
  recordingsBytes: recordingsBytes,
  streams: streams,
  cameras: cameras,
  away: away,
  stopped: stopped,
  offlineSince: offlineSince,
  emptyBy: emptyBy,
  barredUntil: barredUntil,
  oldest: oldest,
  newest: newest,
  unstable: unstable,
  retired: retired,
  grant: grant,
);

/// A server with recording disks, asking for the password where the
/// real one does.
class FakeDisks implements RecordingDiskSource {
  FakeDisks({List<RecordingDisk>? disks, this.volumes = const []})
    : disks = disks ?? [disk(1, streams: 4, cameras: 2)];

  List<RecordingDisk> disks;
  RecordingPool pool = const RecordingPool(
    total: 4 * _tb,
    free: 2 * _tb,
    recordingsBytes: _tb,
    taking: 1,
  );
  List<DiskVolume> volumes;

  /// Thrown by every call, as an older server does.
  Object? failWith;

  /// What each call was asked, in order.
  final calls = <String>[];

  /// What adding answers for each path: a status (201, 202 or 200) or an
  /// error to throw.
  final adds = <String, Object>{};

  RecordingDiskDetail? detail;

  void _step(String password) {
    if (password.isEmpty) {
      throw const PasswordRequired(403, 'enter your password to do this');
    }
  }

  @override
  Future<RecordingDisks> recordingDisks() async {
    calls.add('list');
    if (failWith case final e?) throw e;
    return RecordingDisks(disks: disks, pool: pool);
  }

  @override
  Future<RecordingDiskDetail> recordingDisk(int id) async {
    calls.add('get $id');
    return detail ??
        RecordingDiskDetail(disk: disks.firstWhere((d) => d.id == id));
  }

  @override
  Future<List<DiskVolume>> recordingDiskVolumes() async {
    calls.add('volumes');
    return volumes;
  }

  @override
  Future<DiskAdded> addRecordingDisk(
    String path, {
    String label = '',
    double? reserveGb,
    bool adopt = false,
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    calls.add('add $path${adopt ? ' adopt' : ''} $confirmPassword');
    _step(confirmPassword);
    final answer = adds[path] ?? 201;
    if (answer case final DiskRefused e when !(adopt && e.code == 'foreign')) {
      throw e;
    }
    final status = answer is int ? answer : 201;
    final d = status == 202
        ? disk(
            3,
            state: DiskState.noAccess,
            grant: const DiskGrant(
              kind: 'command',
              text: '',
              command: 'icacls "E:\\Amax VMS Recordings" /grant x',
            ),
          )
        : status == 200
        ? disk(1, label: 'Disk 1')
        : disk(3);
    if (status != 200) disks = [...disks, d];
    return (status: status, disk: d);
  }

  @override
  Future<RecordingDisk> updateRecordingDisk(
    int id, {
    String? label,
    String? mode,
    bool setReserve = false,
    double? reserveGb,
    bool useFound = false,
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    calls.add(
      [
        'update $id',
        if (label != null) 'label=$label',
        if (mode != null) 'mode=$mode',
        if (setReserve) 'reserve=$reserveGb',
        if (useFound) 'use_found',
        if (confirmPassword.isNotEmpty) 'password',
      ].join(' '),
    );
    final d = disks.firstWhere((d) => d.id == id);
    // As the server: more free space kept, or a folder taken as it is,
    // needs the password.
    final rises = setReserve && (reserveGb ?? 0) * (1 << 30) > d.reserve;
    if (rises || useFound) _step(confirmPassword);
    final next = disk(
      id,
      label: label ?? d.label,
      mode: mode ?? d.mode,
      streams: mode == 'drain' ? 0 : d.streams,
      recordingsBytes: d.recordingsBytes,
    );
    disks = [for (final x in disks) x.id == id ? next : x];
    return next;
  }

  @override
  Future<DiskRemoved> removeRecordingDisk(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    calls.add('remove $id $confirmPassword');
    final d = disks.firstWhere((d) => d.id == id);
    if (d.recordingsBytes > 0) _step(confirmPassword);
    if (disks.length == 1) {
      throw const DiskRefused(
        409,
        'no other disk can take its recordings',
        code: 'last_disk',
      );
    }
    disks = [
      for (final x in disks)
        if (x.id != id) x,
    ];
    return (
      id: id,
      label: d.label,
      path: d.path,
      recordingsBytes: d.recordingsBytes,
      oldest: d.oldest,
      newest: d.newest,
    );
  }
}

Future<void> pumpTab(WidgetTester tester, FakeDisks src, {Board? board}) async {
  setSize(tester, const Size(1000, 1400));
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: RecordingDisksTab(source: src, board: board),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> menu(WidgetTester tester, int id, String item) async {
  await tester.tap(
    find.descendant(
      of: find.byKey(ValueKey('disk $id')),
      matching: find.byTooltip('Disk actions'),
    ),
  );
  await tester.pumpAndSettle();
  await tester.tap(find.text(item).last);
  await tester.pumpAndSettle();
}

Future<void> givePassword(WidgetTester tester) async {
  expect(find.text('Confirm it’s you'), findsOneWidget);
  await tester.enterText(
    find.byKey(const ValueKey('identity-password')),
    'right',
  );
  await tester.tap(find.byKey(const ValueKey('identity-confirm')));
  await tester.pumpAndSettle();
}

/// A disk that is not a server's own, for the probe: a settings source
/// with recording disks, or an older one without.
class DiskAdmin extends FakeAdmin implements RecordingDiskSource {
  DiskAdmin(this.disks);

  final FakeDisks disks;

  @override
  Future<RecordingDisks> recordingDisks() => disks.recordingDisks();
  @override
  Future<RecordingDiskDetail> recordingDisk(int id) => disks.recordingDisk(id);
  @override
  Future<List<DiskVolume>> recordingDiskVolumes() =>
      disks.recordingDiskVolumes();
  @override
  Future<DiskAdded> addRecordingDisk(
    String path, {
    String label = '',
    double? reserveGb,
    bool adopt = false,
    String confirmPassword = '',
    String confirmCode = '',
  }) => disks.addRecordingDisk(
    path,
    adopt: adopt,
    confirmPassword: confirmPassword,
  );
  @override
  Future<RecordingDisk> updateRecordingDisk(
    int id, {
    String? label,
    String? mode,
    bool setReserve = false,
    double? reserveGb,
    bool useFound = false,
    String confirmPassword = '',
    String confirmCode = '',
  }) => disks.updateRecordingDisk(id, label: label, mode: mode);
  @override
  Future<DiskRemoved> removeRecordingDisk(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => disks.removeRecordingDisk(id, confirmPassword: confirmPassword);
}

void main() {
  group('state chips and lines', () {
    final since = DateTime(2026, 12, 10, 14, 5);
    String chip(RecordingDisk d, {bool poolFull = false}) =>
        diskStateText(d, poolFull: poolFull).$1;
    String line(RecordingDisk d, {bool poolFull = false}) =>
        diskStateText(d, poolFull: poolFull).$3;
    HealthLevel level(RecordingDisk d) => diskStateText(d).$2;

    test('working disks', () {
      expect(chip(disk(1, streams: 2)), 'Recording');
      expect(chip(disk(1)), 'Ready');
      expect(level(disk(1)), HealthLevel.ok);
      expect(line(disk(1)), isEmpty);
    });

    test('a disk not connected', () {
      // As the server sends it: the cameras that would record onto it are
      // away (on another disk) or stopped (nowhere), never its streams.
      RecordingDisk off({int away = 0, int stopped = 0, int id = 2}) =>
          RecordingDisk.fromJson({
            'id': id,
            'label': 'Disk $id',
            'state': 'offline',
            'reason': 'missing_folder',
            'offline_since': since.toUtc().toIso8601String(),
            'streams': 0,
            'away': away,
            'stopped': stopped,
          });
      final d = off(away: 2);
      expect(chip(d), 'Not connected');
      expect(level(d), HealthLevel.critical);
      expect(
        line(d),
        'Not connected since 14:05. Its cameras moved to other disks. The '
        'video recorded on it plays again when it is back.',
      );
      // An upgraded single-disk install whose only disk is unplugged:
      // every camera stops.
      expect(
        line(off(stopped: 3)),
        'Not connected since 14:05. No other disk can take its cameras, so '
        '3 cameras are not recording. The video recorded on it plays again '
        'when it is back.',
      );
      expect(
        line(off(stopped: 1, away: 2)),
        contains('so 1 camera is not recording.'),
      );
      // No camera would record onto it.
      expect(
        line(off()),
        'Not connected since 14:05. The video recorded on it plays again '
        'when it is back.',
      );
      // The recordings folder in use, when it is no recording disk, is
      // where every camera records.
      expect(
        line(off(id: 0)),
        'Not connected since 14:05. No camera is recording. The video '
        'recorded on it plays again when it is back.',
      );
      final marker = disk(
        2,
        state: DiskState.offline,
        reason: DiskReason.missingMarker,
      );
      expect(chip(marker), 'Not connected');
      expect(line(marker), contains('choose Use this folder as it is'));
      final wrong = disk(
        2,
        state: DiskState.offline,
        reason: DiskReason.wrongDisk,
      );
      expect(chip(wrong), 'Different disk');
      expect(line(wrong), 'A different disk is connected at this folder.');
    });

    test('disk errors', () {
      RecordingDisk err(
        DiskReason r, {
        int streams = 0,
        int away = 0,
        int stopped = 0,
      }) => disk(
        2,
        state: DiskState.error,
        reason: r,
        streams: streams,
        away: away,
        stopped: stopped,
      );
      expect(chip(err(DiskReason.readOnly)), 'Read-only');
      expect(
        line(err(DiskReason.readOnly, away: 2)),
        'The disk has become read-only, often after a disk error. Its '
        'cameras moved to other disks.',
      );
      expect(
        line(err(DiskReason.readOnly, stopped: 3)),
        'The disk has become read-only, often after a disk error. No other '
        'disk can take its cameras, so 3 cameras are not recording.',
      );
      expect(
        line(err(DiskReason.readOnly)),
        'The disk has become read-only, often after a disk error.',
      );
      expect(
        line(
          RecordingDisk.fromJson({
            'id': 2,
            'state': 'error',
            'reason': 'not_answering',
            'streams': 0,
            'stopped': 1,
          }),
        ),
        'The disk stopped answering. No other disk can take its cameras, so '
        '1 camera is not recording.',
      );
      expect(
        line(
          RecordingDisk.fromJson({
            'id': 2,
            'state': 'error',
            'reason': 'io_error',
            'away': 4,
          }),
        ),
        'The disk reports read or write errors. Its cameras moved to other '
        'disks.',
      );
      expect(
        line(disk(0, state: DiskState.error, reason: DiskReason.readOnly)),
        'The disk has become read-only, often after a disk error. No camera '
        'is recording.',
      );
      expect(chip(err(DiskReason.ioError)), 'Disk errors');
      expect(
        line(err(DiskReason.ioError, streams: 1)),
        'The disk reports read or write errors. No other disk can take its '
        'cameras, so they keep recording on it.',
      );
      expect(chip(err(DiskReason.notAnswering)), 'Not answering');
      expect(chip(err(DiskReason.writeErrors)), 'Recording failed');
      expect(level(err(DiskReason.writeErrors)), HealthLevel.warning);
      final barred = DateTime(2026, 12, 10, 15, 30);
      RecordingDisk failing({int streams = 0, int away = 0, int stopped = 0}) =>
          disk(
            2,
            state: DiskState.error,
            reason: DiskReason.writeErrors,
            barredUntil: barred,
            streams: streams,
            away: away,
            stopped: stopped,
          );
      expect(
        line(failing(away: 2)),
        'Recording on it kept failing, so its cameras moved to other disks. '
        'It takes new recordings again at 15:30.',
      );
      expect(
        line(failing(streams: 2)),
        'Recording on it kept failing. No other disk can take its cameras, so '
        'they keep recording on it.',
      );
      expect(
        line(failing(stopped: 2)),
        'Recording on it kept failing. No other disk can take its cameras, so '
        '2 cameras are not recording. It takes new recordings again at '
        '15:30.',
      );
      expect(
        line(failing()),
        'Recording on it kept failing. It takes new recordings again at '
        '15:30.',
      );
      expect(chip(err(DiskReason.link)), 'Not usable');
      expect(line(err(DiskReason.link)), contains('Pick the real folder'));
      expect(chip(err(DiskReason.none)), 'Disk error');
    });

    test('full, waiting for access, stopped and unknown', () {
      final full = disk(2, state: DiskState.full);
      expect(chip(full), 'Full');
      expect(level(full), HealthLevel.warning);
      expect(
        line(full),
        'New recordings go to other disks. Its video is kept until it passes '
        'retention.',
      );
      expect(
        line(full, poolFull: true),
        'Every disk is full: the oldest recordings on it are deleted to make '
        'room.',
      );
      final waiting = disk(2, state: DiskState.noAccess);
      expect(chip(waiting), 'Waiting for access');
      expect(level(waiting), HealthLevel.warning);
      final draining = disk(
        2,
        mode: 'drain',
        state: DiskState.draining,
        recordingsBytes: 10,
        emptyBy: DateTime(2027, 1, 9, 12),
      );
      expect(chip(draining), 'Not taking new recordings');
      expect(
        line(draining),
        'Its video plays and is deleted as it passes retention: empty by '
        'about 9 Jan. Bookmarked video stays until the bookmark is removed.',
      );
      expect(line(disk(2, mode: 'drain')), 'Empty. You can remove it.');
      expect(chip(disk(2, state: DiskState.unknown)), 'Unknown');
    });

    test('the state words parse, unknown ones too', () {
      expect(DiskState.parse('no_access'), DiskState.noAccess);
      expect(DiskState.parse('melted'), DiskState.unknown);
      expect(DiskReason.parse('wrong_disk'), DiskReason.wrongDisk);
    });
  });

  test('the pool says how much room the disks have', () {
    expect(
      PoolCard.lines(
        const RecordingPool(
          total: 8 * _tb,
          free: 2 * _tb,
          recordingsBytes: 5 * _tb,
          daysHeld: 20,
          retentionTargetDays: 30,
          retentionMet: false,
          taking: 2,
          notRecording: 3,
          full: true,
        ),
      ),
      [
        '2.0 TB free of 8.0 TB on 2 disks. Recordings use 5.0 TB.',
        'At the current rate the disks hold about 20 days, so the oldest are '
            'deleted before 30 days.',
        'All disks are full: the oldest recordings are deleted to make room.',
        '3 cameras are not recording: no disk can take them.',
      ],
    );
    expect(
      PoolCard.lines(
        const RecordingPool(
          total: 4 * _tb,
          free: 2 * _tb,
          daysHeld: 1,
          taking: 1,
          notRecording: 1,
        ),
      ),
      [
        '2.0 TB free of 4.0 TB on 1 disk. Recordings use 0 bytes.',
        'At the current rate the disk holds about 1 day.',
        '1 camera is not recording: no disk can take it.',
      ],
    );
  });

  test('refusals in words', () {
    const labels = {1: 'Disk 1', 2: 'Yard disk'};
    String say(DiskRefused e, {String path = ''}) =>
        diskRefusalText(e, path: path, labels: labels);
    expect(
      say(const DiskRefused(409, '', code: 'same_disk', diskId: 2)),
      'That folder shares its space with “Yard disk”. Use one folder per '
      'disk.',
    );
    expect(
      say(const DiskRefused(409, '', code: 'nested', diskId: 1)),
      'That folder is inside “Disk 1”, or holds it. Pick a folder on another '
      'disk.',
    );
    expect(
      say(const DiskRefused(409, '', code: 'not_empty')),
      'The folder already holds other files. Pick an empty folder.',
    );
    expect(
      say(const DiskRefused(409, '', code: 'already_added', diskId: 2)),
      'That folder is already “Yard disk”.',
    );
    expect(
      say(const DiskRefused(409, '', code: 'belongs_to', diskId: 7)),
      'That folder holds “Disk 7”. Connect the right disk, or remove “Disk 7” '
      'first.',
    );
    expect(
      say(
        const DiskRefused(400, '', code: 'not_connected', why: 'mapped_drive'),
      ),
      contains('drive letters mapped by a person'),
    );
    expect(
      say(const DiskRefused(400, '', code: 'not_connected'), path: '/mnt/x'),
      'The server can’t see /mnt/x. Check that its disk is connected.',
    );
    expect(
      say(const DiskRefused(400, '', code: 'bad_path', why: 'mount_root')),
      'Pick a folder on that disk, not the disk itself.',
    );
    expect(
      say(const DiskRefused(400, '', code: 'bad_path', why: 'home')),
      'That is a person’s home folder. Pick a folder in it.',
    );
    expect(
      say(const DiskRefused(400, '', code: 'bad_path', why: 'system')),
      'That is a system folder. Pick a folder on another disk.',
    );
    expect(
      say(const DiskRefused(409, '', code: 'last_disk')),
      'Add another disk first: no other disk can take its recordings.',
    );
    expect(
      say(const DiskRefused(409, '', code: 'fixed')),
      contains('Amax Server Admin Tool'),
    );
    expect(
      say(const DiskRefused(409, 'something new', code: 'new_code')),
      'something new',
    );
  });

  test('the remove dialog says what stays, and what it holds', () {
    // Its last count may be old: the server counts it again, and asks
    // for the password if it finds recordings.
    expect(
      RemoveDiskDialog.text(disk(2)),
      'It held no recordings when last counted. The server counts it again '
      'before it is removed.',
    );
    // Cameras move only if another disk can take them.
    expect(
      RemoveDiskDialog.text(disk(2, streams: 2, cameras: 1)),
      'It held no recordings when last counted. The server counts it again '
      'before it is removed. The cameras recording on it move to another '
      'disk first. If no other disk can take them, it is not removed.',
    );
    // One day's video is not "from 16 Dec to 16 Dec".
    expect(
      RemoveDiskDialog.text(
        disk(
          2,
          recordingsBytes: 2000000,
          oldest: DateTime(2026, 12, 16, 9),
          newest: DateTime(2026, 12, 16, 19),
        ),
      ),
      startsWith('Its 2.0 MB of recordings, from 16 Dec, will no longer play,'),
    );
    final d = disk(
      2,
      recordingsBytes: 1400000000000,
      oldest: DateTime(2026, 11, 15, 12),
      newest: DateTime(2026, 12, 10, 12),
    );
    expect(
      RemoveDiskDialog.text(d, bookmarks: 3, incidents: 1),
      'Its 1.4 TB of recordings, from 15 Nov to 10 Dec, will no longer play, '
      'and the server won’t delete them: they stay in /mnt/video2/amaxvms '
      'until you delete them yourself. 3 bookmarks and 1 incident have video '
      'on it. To keep the video, choose Stop new recordings instead, and '
      'remove the disk once it is empty. You can add the folder again later '
      'to play its video.',
    );
    expect(
      RemoveDiskDialog.text(d, bookmarks: 1),
      contains(' 1 bookmark has video on it.'),
    );
  });

  test('the System tab names disks that are not working', () {
    expect(
      diskProblemLines([
        disk(1),
        disk(2, state: DiskState.offline),
        disk(3, state: DiskState.offline, reason: DiskReason.wrongDisk),
        disk(4, state: DiskState.full),
        disk(5, state: DiskState.noAccess),
        disk(6, state: DiskState.error, reason: DiskReason.readOnly),
        disk(7, mode: 'drain', state: DiskState.draining),
      ]),
      [
        '“Disk 2” is not connected.',
        '“Disk 3” has a different disk connected.',
        '“Disk 4” is full.',
        '“Disk 5” is waiting for access.',
        '“Disk 6” has a problem: read-only.',
      ],
    );
  });

  group('the Recording disks tab', () {
    testWidgets('shows each disk with its state and space', (tester) async {
      final src = FakeDisks(
        disks: [
          disk(
            1,
            streams: 4,
            cameras: 42,
            recordingsBytes: 1400000000000,
            oldest: DateTime(2026, 11, 15, 12),
          ),
          disk(
            2,
            label: 'Yard disk',
            state: DiskState.offline,
            reason: DiskReason.missingFolder,
            total: null,
            free: null,
            unstable: true,
          ),
          disk(3, retired: true),
        ],
      );
      await pumpTab(tester, src);
      expect(find.text(recordingDisksHelp), findsOneWidget);
      expect(find.text(recordingDisksMore), findsNothing);
      await tester.tap(find.text('More'));
      await tester.pumpAndSettle();
      expect(find.text(recordingDisksMore), findsOneWidget);
      expect(find.text('All disks'), findsOneWidget);
      expect(
        find.text(
          '4.0 TB · 2.0 TB free · recordings use 1.4 TB · 42 cameras '
          'record here · oldest video 15 Nov',
        ),
        findsOneWidget,
      );
      expect(find.text('Recording'), findsOneWidget);
      expect(find.text('Not connected'), findsOneWidget);
      expect(find.text('Unstable'), findsOneWidget);
      expect(find.textContaining('dropped out several times'), findsOneWidget);
      expect(find.text('Ready'), findsOneWidget);
      expect(
        find.textContaining('recorded here before its recordings folder'),
        findsOneWidget,
      );
    });

    testWidgets('a disk waiting for access says how to give it', (
      tester,
    ) async {
      final src = FakeDisks(
        disks: [
          disk(1, streams: 2),
          disk(
            2,
            state: DiskState.noAccess,
            reason: DiskReason.noAccess,
            grant: const DiskGrant(
              kind: 'command',
              text: '',
              command: 'icacls "E:\\Amax VMS Recordings" /grant x',
            ),
          ),
        ],
      );
      await pumpTab(tester, src);
      expect(find.text('Waiting for access'), findsOneWidget);
      expect(find.text('Give the server access'), findsOneWidget);
      expect(
        find.text('icacls "E:\\Amax VMS Recordings" /grant x'),
        findsOneWidget,
      );
      expect(find.textContaining('choose Give access'), findsOneWidget);
    });

    testWidgets('stopping and resuming new recordings', (tester) async {
      final src = FakeDisks(
        disks: [disk(1, streams: 2), disk(2, streams: 1, recordingsBytes: 9)],
      );
      await pumpTab(tester, src);
      await menu(tester, 2, 'Stop new recordings');
      expect(src.calls, contains('update 2 mode=drain'));
      expect(
        find.text(
          '“Disk 2” takes no new recordings. Its cameras move to '
          'other disks.',
        ),
        findsOneWidget,
      );
      ScaffoldMessenger.of(tester.element(find.byType(RecordingDisksTab)))
          .removeCurrentSnackBar();
      await tester.pumpAndSettle();
      // The list is read again: the disk now offers to take recordings.
      await menu(tester, 2, 'Take new recordings');
      expect(src.calls, contains('update 2 mode=record'));
      expect(find.text('“Disk 2” takes new recordings again.'), findsOneWidget);
    });

    testWidgets('renaming a disk', (tester) async {
      final src = FakeDisks(disks: [disk(1), disk(2)]);
      await pumpTab(tester, src);
      await menu(tester, 2, 'Rename');
      await tester.enterText(find.byType(TextField), 'Yard disk');
      await tester.tap(find.widgetWithText(FilledButton, 'Rename'));
      await tester.pumpAndSettle();
      expect(src.calls, contains('update 2 label=Yard disk'));
      expect(find.text('Yard disk'), findsOneWidget);
    });

    testWidgets('keeping more free space asks for the password', (
      tester,
    ) async {
      final src = FakeDisks(disks: [disk(1), disk(2, reserveSet: true)]);
      await pumpTab(tester, src);
      await menu(tester, 2, 'Free space to keep…');
      expect(find.text('Use the default'), findsOneWidget);
      await tester.enterText(find.byType(TextField), '80');
      await tester.pump();
      expect(
        find.text('Keeping more free space deletes recordings now.'),
        findsOneWidget,
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      await givePassword(tester);
      expect(src.calls.where((c) => c.startsWith('update')), [
        'update 2 reserve=80.0',
        'update 2 reserve=80.0 password',
      ]);
      expect(find.text('“Disk 2” keeps 80 GB free.'), findsOneWidget);

      // Less needs no password; the default is the server's own.
      src.calls.clear();
      await menu(tester, 1, 'Free space to keep…');
      expect(find.text('Use the default'), findsNothing);
      await tester.enterText(find.byType(TextField), '10');
      await tester.pump();
      expect(
        find.text('Keeping more free space deletes recordings now.'),
        findsNothing,
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(find.text('Confirm it’s you'), findsNothing);
      expect(src.calls, contains('update 1 reserve=10.0'));
    });

    testWidgets('the recordings folder that is no disk has no actions', (
      tester,
    ) async {
      final src = FakeDisks(disks: [disk(0, label: 'Recordings folder')]);
      await pumpTab(tester, src);
      final card = find.byKey(const ValueKey('disk 0'));
      expect(card, findsOneWidget);
      expect(
        find.descendant(of: card, matching: find.byTooltip('Disk actions')),
        findsNothing,
      );
      expect(
        find.descendant(
          of: card,
          matching: find.text(
            'This folder is not a recording disk yet, so it can’t be '
            'changed here. Add it with Add disk to make it one.',
          ),
        ),
        findsOneWidget,
      );
    });

    testWidgets('a folder found without its marker can be used as it is', (
      tester,
    ) async {
      final src = FakeDisks(
        disks: [
          disk(1, streams: 1),
          disk(2, state: DiskState.offline, reason: DiskReason.missingMarker),
        ],
      );
      await pumpTab(tester, src);
      // Only offered where it helps.
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('disk 1')),
          matching: find.byTooltip('Disk actions'),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Use this folder as it is…'), findsNothing);
      await tester.tapAt(Offset.zero);
      await tester.pumpAndSettle();

      await menu(tester, 2, 'Use this folder as it is…');
      expect(find.textContaining('Do this only if the right disk'), findsOne);
      await tester.tap(find.text('Use folder'));
      await tester.pumpAndSettle();
      await givePassword(tester);
      expect(src.calls, contains('update 2 use_found password'));
      expect(
        find.text('“Disk 2” uses /mnt/video2/amaxvms again.'),
        findsOneWidget,
      );
    });

    testWidgets('removing a disk says what stays and asks for the password', (
      tester,
    ) async {
      final d2 = disk(
        2,
        recordingsBytes: 1400000000000,
        oldest: DateTime(2026, 11, 15, 12),
        newest: DateTime(2026, 12, 10, 12),
      );
      final src = FakeDisks(disks: [disk(1, streams: 1), d2])
        ..detail = RecordingDiskDetail(
          disk: d2,
          bookmarks: [
            Bookmark(id: 1, cameraId: 1, start: DateTime(2026, 12), note: ''),
          ],
          incidents: const [(id: 4, title: 'Break-in', status: 'open')],
        );
      await pumpTab(tester, src);
      await menu(tester, 2, 'Remove…');
      expect(find.text('Remove “Disk 2”?'), findsOneWidget);
      expect(src.calls, contains('get 2'));
      expect(
        find.textContaining('1 bookmark and 1 incident have video on it.'),
        findsOneWidget,
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Remove disk'));
      await tester.pumpAndSettle();
      await givePassword(tester);
      expect(src.calls, contains('remove 2 right'));
      expect(
        find.text(
          '“Disk 2” removed. Its recordings stay in '
          '/mnt/video2/amaxvms.',
        ),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('disk 2')), findsNothing);
    });

    testWidgets('the last disk can not be removed', (tester) async {
      final src = FakeDisks(disks: [disk(1, streams: 1)]);
      await pumpTab(tester, src);
      await menu(tester, 1, 'Remove…');
      await tester.tap(find.widgetWithText(FilledButton, 'Remove disk'));
      await tester.pumpAndSettle();
      expect(
        find.text(
          'Add another disk first: no other disk can take its '
          'recordings.',
        ),
        findsOneWidget,
      );
      // The dialog stays open, with the refusal in it.
      expect(find.text('Remove “Disk 1”?'), findsOneWidget);
    });

    testWidgets('a server before 0.22 says it has one folder', (tester) async {
      final src = FakeDisks()
        ..failWith = const NotOnServer(404, 'The server answered 404.');
      await pumpTab(tester, src);
      expect(
        find.text(
          'This server keeps recordings in one folder. Update the '
          'server to add disks.',
        ),
        findsOneWidget,
      );
      expect(recordingDisksKnown(src), isFalse);
    });

    testWidgets('reads the disks again when they change', (tester) async {
      final board = Board(FakeSource());
      addTearDown(board.dispose);
      final src = FakeDisks();
      await pumpTab(tester, src, board: board);
      expect(src.calls, ['list']);
      board.apply(VmsEvent(id: 'd', type: 'storage.disks', at: DateTime.now()));
      await tester.pumpAndSettle();
      expect(src.calls, ['list', 'list']);
    });
  });

  group('adding a disk', () {
    const vols = [
      DiskVolume(
        volume: Volume(
          path: '/',
          total: 500000000000,
          free: 100000000000,
          system: true,
        ),
        diskId: 1,
      ),
      DiskVolume(
        volume: Volume(
          path: '/media/sam/Video2',
          label: 'Video2',
          total: 8 * _tb,
          free: 8 * _tb,
          folder: '/media/sam/Video2/Amax VMS Recordings',
        ),
        mountWarning: 'desktop',
      ),
    ];

    Future<void> open(WidgetTester tester, FakeDisks src) async {
      await pumpTab(tester, src);
      await tester.tap(find.widgetWithText(FilledButton, 'Add disk'));
      await tester.pumpAndSettle();
    }

    // "Checking the disk…" turns while the password is asked for.
    Future<void> add(WidgetTester tester) async {
      await tester.tap(find.widgetWithText(FilledButton, 'Add disk').last);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
    }

    testWidgets('picks a disk and its folder, then asks for the password', (
      tester,
    ) async {
      final src = FakeDisks(volumes: vols);
      await open(tester, src);
      expect(find.text('Add a recording disk'), findsOneWidget);
      // The disk already in use can't be picked again.
      expect(find.text('In use as Disk 1'), findsOneWidget);
      // The free disk is picked, with its folder ready to change.
      final folder = find.widgetWithText(TextField, 'Recordings go in');
      expect(
        tester.widget<TextField>(folder).controller!.text,
        '/media/sam/Video2/Amax VMS Recordings',
      );
      expect(find.text(mountWarningText('desktop')), findsOneWidget);
      await tester.enterText(folder, '/media/sam/Video2/cctv');
      await add(tester);
      await givePassword(tester);
      expect(src.calls.where((c) => c.startsWith('add')), [
        'add /media/sam/Video2/cctv ',
        'add /media/sam/Video2/cctv right',
      ]);
      expect(
        find.text('“Disk 3” added. New recordings can go there now.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('disk 3')), findsOneWidget);
    });

    testWidgets('another folder, with the refusal in words', (tester) async {
      final src = FakeDisks(volumes: vols)
        ..adds['/mnt/video'] = const DiskRefused(
          409,
          'nested',
          code: 'nested',
          diskId: 1,
        );
      await open(tester, src);
      await tester.tap(find.text('Another folder'));
      await tester.pumpAndSettle();
      expect(find.text(mountWarningText('desktop')), findsNothing);
      await tester.enterText(
        find.widgetWithText(
          TextField,
          'E:\\Amax VMS Recordings, '
          '/mnt/video2/amaxvms or \\\\nas\\video\\amaxvms',
        ),
        '/mnt/video',
      );
      await add(tester);
      await givePassword(tester);
      expect(
        find.text(
          'That folder is inside “Disk 1”, or holds it. Pick a '
          'folder on another disk.',
        ),
        findsOneWidget,
      );
      // Still open, to pick another.
      expect(find.text('Add a recording disk'), findsOneWidget);
    });

    testWidgets('a folder from another server is added only when told', (
      tester,
    ) async {
      final src = FakeDisks(volumes: vols)
        ..adds['/media/sam/Video2/Amax VMS Recordings'] = const DiskRefused(
          409,
          'foreign',
          code: 'foreign',
          server: 'srv-2',
        );
      await open(tester, src);
      await add(tester);
      await givePassword(tester);
      expect(find.text('Recordings from another server'), findsOneWidget);
      await tester.tap(find.text('Add anyway'));
      await tester.pumpAndSettle();
      // Not asked for the password again.
      expect(find.text('Confirm it’s you'), findsNothing);
      expect(
        src.calls.where((c) => c.startsWith('add')).last,
        'add /media/sam/Video2/Amax VMS Recordings adopt right',
      );
      expect(find.textContaining('added.'), findsOneWidget);
    });

    testWidgets('a disk the server can not write to yet shows how', (
      tester,
    ) async {
      final src = FakeDisks(volumes: vols)
        ..adds['/media/sam/Video2/Amax VMS Recordings'] = 202;
      await open(tester, src);
      await add(tester);
      await givePassword(tester);
      expect(find.text('“Disk 3” is saved'), findsOneWidget);
      expect(find.text('Give the server access'), findsOneWidget);
      expect(
        find.text('icacls "E:\\Amax VMS Recordings" /grant x'),
        findsOneWidget,
      );
      await tester.tap(find.text('Done'));
      await tester.pumpAndSettle();
      expect(
        find.text(
          '“Disk 3” is waiting for access. It is used once the '
          'server can write to it.',
        ),
        findsOneWidget,
      );
    });

    testWidgets('a listed disk found at a new folder is moved there', (
      tester,
    ) async {
      final src = FakeDisks(volumes: vols)
        ..adds['/media/sam/Video2/Amax VMS Recordings'] = 200;
      await open(tester, src);
      await add(tester);
      await givePassword(tester);
      expect(
        find.text('“Disk 1” is now at /mnt/video1/amaxvms.'),
        findsOneWidget,
      );
    });
  });

  group('the grant for each kind', () {
    Future<void> pump(WidgetTester tester, DiskGrant g) => tester.pumpWidget(
      MaterialApp(
        home: Scaffold(body: GrantView(grant: g)),
      ),
    );

    testWidgets('a command to run', (tester) async {
      await pump(
        tester,
        const DiskGrant(kind: 'command', text: '', command: 'chown x /mnt/v'),
      );
      expect(find.textContaining('run this as an administrator'), findsOne);
      expect(find.text('chown x /mnt/v'), findsOneWidget);
      expect(find.byTooltip('Copy'), findsOneWidget);
    });

    testWidgets('a disk to mount again', (tester) async {
      await pump(
        tester,
        const DiskGrant(
          kind: 'mount',
          text: 'The disk is mounted read-only.',
          command: 'sudo mount -o remount,rw /mnt/v',
        ),
      );
      expect(find.text('The disk is mounted read-only.'), findsOneWidget);
      expect(find.textContaining('Then remount the disk.'), findsOneWidget);
    });

    testWidgets('a network share', (tester) async {
      await pump(
        tester,
        const DiskGrant(
          kind: 'share',
          text: 'Give the server’s account write access on the NAS.',
          command: '',
        ),
      );
      expect(
        find.text('Give the server’s account write access on the NAS.'),
        findsOneWidget,
      );
      expect(find.byTooltip('Copy'), findsNothing);
    });
  });

  group('Server settings', () {
    Future<void> pumpSettings(WidgetTester tester, DiskAdmin a) async {
      setSize(tester, const Size(1300, 900));
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: SettingsPage(source: a, me: me),
        ),
      );
      await tester.pumpAndSettle();
    }

    testWidgets('shows Recording disks beside System', (tester) async {
      final a = DiskAdmin(FakeDisks());
      await pumpSettings(tester, a);
      expect(find.widgetWithText(Tab, 'Recording disks'), findsOneWidget);
      expect(
        find.text('Where video is kept; add a disk when it fills up'),
        findsOneWidget,
      );
      await tester.tap(find.widgetWithText(Tab, 'Recording disks'));
      await tester.pumpAndSettle();
      expect(find.text(recordingDisksHelp), findsOneWidget);
    });

    testWidgets('leaves it out for a server before 0.22', (tester) async {
      final a = DiskAdmin(
        FakeDisks()..failWith = const NotOnServer(404, 'not found'),
      );
      await pumpSettings(tester, a);
      expect(find.widgetWithText(Tab, 'Recording disks'), findsNothing);
      expect(
        find.text('Where video is kept; add a disk when it fills up'),
        findsNothing,
      );
      expect(
        find.text(
          'Storage, retention, email server and how the server is running',
        ),
        findsOneWidget,
      );
      expect(recordingDisksKnown(a), isFalse);
    });

    testWidgets('the command palette offers the tab unless the server is '
        'older', (tester) async {
      Future<bool> offered(DiskAdmin a) async {
        final board = await loadedBoard();
        await pumpShell(tester, board, FakeHealth(), role: 'admin', admin: a);
        await press(tester, LogicalKeyboardKey.keyK, control: true);
        await tester.enterText(paletteBox(), 'recording disks');
        await tester.pumpAndSettle();
        final found = find.text('Open recording disks').evaluate().isNotEmpty;
        await press(tester, LogicalKeyboardKey.escape);
        board.dispose();
        return found;
      }

      // Not known yet: offered.
      expect(await offered(DiskAdmin(FakeDisks())), isTrue);
      // Known to be older, once Server settings has asked.
      final older = DiskAdmin(
        FakeDisks()..failWith = const NotOnServer(404, 'not found'),
      );
      await pumpSettings(tester, older);
      expect(recordingDisksKnown(older), isFalse);
      expect(await offered(older), isFalse);
    });

    testWidgets('the System tab sums up the disks and names their problems', (
      tester,
    ) async {
      final a = DiskAdmin(FakeDisks());
      a.system = SystemInfo(
        version: '0.22.0',
        mediaAvailable: true,
        retentionDays: 30,
        diskTotal: 8 * _tb,
        diskFree: 4 * _tb,
        minFree: 100000000000,
        recordingsBytes: 3 * _tb,
        cameras: [
          CameraStorage(
            cameraId: 1,
            name: 'Gate',
            bytes: 400000000000,
            oldest: DateTime(2026, 11, 10),
            recordsOn: const {'hi': 2},
          ),
        ],
        disks: [
          disk(1, streams: 1),
          disk(2, label: 'Yard disk', streams: 1),
          disk(3, state: DiskState.offline),
        ],
      );
      await pumpSettings(tester, a);
      await tester.tap(find.widgetWithText(Tab, 'System'));
      await tester.pumpAndSettle();
      expect(find.text('Recording disks'), findsWidgets);
      expect(find.textContaining('on 2 disks'), findsOneWidget);
      expect(find.text('“Disk 3” is not connected.'), findsOneWidget);
      expect(find.textContaining('· records on Yard disk'), findsOneWidget);
      await tester.tap(find.text('Open recording disks'));
      await tester.pumpAndSettle();
      expect(find.text(recordingDisksHelp), findsOneWidget);
    });
  });

  group('the recordings list', () {
    test('reads which disks are not connected', () {
      expect(parseUnavailable(null), isEmpty);
      expect(parseUnavailable(''), isEmpty);
      expect(
        parseUnavailable(
          '2;from=2026-12-10T08:00:00Z;to=2026-12-10T10:00:00Z, 3;from=2026-12-10T11:00:00Z, x, 0',
        ),
        [
          UnavailableDisk(
            2,
            from: DateTime.utc(2026, 12, 10, 8),
            to: DateTime.utc(2026, 12, 10, 10),
          ),
          UnavailableDisk(3, from: DateTime.utc(2026, 12, 10, 11)),
          const UnavailableDisk(0),
        ],
      );
    });

    test('shades the known spans within the day', () {
      final day = DateTime.utc(2026, 12, 10);
      final next = DateTime.utc(2026, 12, 11);
      expect(
        unavailableSpans(
          [
            UnavailableDisk(3, from: DateTime.utc(2026, 12, 10, 20)),
            UnavailableDisk(
              2,
              from: DateTime.utc(2026, 12, 9, 20),
              to: DateTime.utc(2026, 12, 10, 2),
            ),
            // No start: when it holds video is not known.
            const UnavailableDisk(4),
            // Outside the day.
            UnavailableDisk(
              5,
              from: DateTime.utc(2026, 12, 8),
              to: DateTime.utc(2026, 12, 9),
            ),
          ],
          day,
          next,
          now: DateTime.utc(2026, 12, 10, 22),
        ),
        [
          (day, DateTime.utc(2026, 12, 10, 2)),
          (DateTime.utc(2026, 12, 10, 20), DateTime.utc(2026, 12, 10, 22)),
        ],
      );
    });

    test('the timeline bubble names the disk time', () {
      final a = DateTime(2026, 12, 10, 10);
      final b = DateTime(2026, 12, 10, 12);
      final spans = [
        RecordingSpan(DateTime(2026, 12, 10, 11), const Duration(minutes: 5)),
      ];
      expect(
        unavailableTip([(a, b)], spans, DateTime(2026, 12, 10, 10, 30)),
        'Disk not connected 10:00 to 12:00',
      );
      // Recorded video there wins; outside is nothing.
      expect(
        unavailableTip([(a, b)], spans, DateTime(2026, 12, 10, 11, 1)),
        isNull,
      );
      expect(
        unavailableTip([(a, b)], spans, DateTime(2026, 12, 10, 13)),
        isNull,
      );
    });

    test('the banner names the disks for admins only', () {
      final disks = [const UnavailableDisk(3), const UnavailableDisk(2)];
      const labels = {2: 'Yard disk'};
      expect(
        unavailableBanner(disks, labels: labels),
        'Some recordings of this camera are on a disk that is not connected.',
      );
      expect(
        unavailableBanner(disks, labels: labels, admin: true),
        'Some recordings of this camera are on “Yard disk” and “Disk 3”, '
        'which are not connected.',
      );
      expect(
        unavailableBanner(
          [const UnavailableDisk(2)],
          labels: labels,
          admin: true,
        ),
        'Some recordings of this camera are on “Yard disk”, which is not '
        'connected.',
      );
      expect(
        unavailableBanner([const UnavailableDisk(0)], admin: true),
        'Some recordings of this camera are in the recordings folder, which '
        'can’t be read now.',
      );
    });
  });

  group('exports', () {
    test('read what a clip covers from its trailers', () {
      final c = ClipCoverage.fromTrailers({
        'amax-clip-start': '2026-12-10T09:00:10Z',
        'amax-clip-end': '2026-12-10T09:01:00Z',
        'amax-gaps': '2026-12-10T09:00:20Z/2026-12-10T09:00:30Z, bad, 2026-12-10T09:00:40Z/2026-12-10T09:00:45Z',
        'amax-gaps-more': '2',
      });
      expect(c.start, DateTime.utc(2026, 12, 10, 9, 0, 10));
      expect(c.end, DateTime.utc(2026, 12, 10, 9, 1));
      expect(c.gaps, hasLength(2));
      expect(c.moreGaps, 2);
      final none = ClipCoverage.fromTrailers(const {});
      expect(none.start, isNull);
      expect(none.gaps, isEmpty);
    });

    test('a refusal for a disk not connected is told apart', () {
      final e = DiskUnavailable.fromJson(409, {
        'error': 'part of this time is on “Yard disk”, which is not connected',
        'code': 'disk_unavailable',
        'disks': [
          {'id': 2, 'label': 'Yard disk', 'from': '2026-12-10T08:00:00Z'},
        ],
      });
      expect(e?.disks.single.label, 'Yard disk');
      expect(e?.disks.single.to, isNull);
      expect(DiskUnavailable.fromJson(409, {'error': 'busy'}), isNull);
      expect(DiskUnavailable.fromJson(409, null), isNull);
    });

    test('"Clip saved" names the gaps and the time covered', () {
      final from = DateTime(2026, 12, 10, 9);
      final to = DateTime(2026, 12, 10, 9, 1);
      expect(clipCoverageText(null, from: from, to: to), isEmpty);
      expect(
        clipCoverageText(
          ClipCoverage(start: from, end: to),
          from: from,
          to: to,
        ),
        isEmpty,
      );
      expect(
        clipCoverageText(
          ClipCoverage(
            start: DateTime(2026, 12, 10, 9, 0, 10),
            end: to,
            gaps: [
              (
                DateTime(2026, 12, 10, 9, 0, 20),
                DateTime(2026, 12, 10, 9, 0, 30),
              ),
            ],
            moreGaps: 2,
          ),
          from: from,
          to: to,
        ),
        '\n\nThe clip has gaps: 09:00:20 to 09:00:30 and 2 more. The export '
        'record lists them. It covers 09:00:10 to 09:01:00 of the time asked.',
      );
      // On the server's clock, as the timeline gives the times, whatever
      // this device's zone.
      final utc = ClockZone.parse('UTC0')!;
      final tokyo = ClockZone.parse('JST-9')!;
      final a = DateTime.utc(2026, 12, 10, 9);
      final b = a.add(const Duration(minutes: 1));
      final gappy = ClipCoverage(
        start: a.add(const Duration(seconds: 10)),
        end: b,
        gaps: [
          (
            a.add(const Duration(seconds: 20)),
            a.add(const Duration(seconds: 30)),
          ),
        ],
      );
      expect(
        clipCoverageText(gappy, from: a, to: b, zone: utc),
        '\n\nThe clip has gaps: 09:00:20 to 09:00:30. The export record lists '
        'them. It covers 09:00:10 to 09:01:00 of the time asked.',
      );
      expect(
        clipCoverageText(gappy, from: a, to: b, zone: tokyo),
        '\n\nThe clip has gaps: 18:00:20 to 18:00:30. The export record lists '
        'them. It covers 18:00:10 to 18:01:00 of the time asked.',
      );
    });

    testWidgets('asks before exporting the rest', (tester) async {
      late BuildContext ctx;
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) {
              ctx = context;
              return const SizedBox();
            },
          ),
        ),
      );
      const e = DiskUnavailable(
        409,
        'part of this time is on “Yard disk”, which is not connected',
      );
      var asked = askExportTheRest(ctx, e);
      await tester.pumpAndSettle();
      expect(find.text('Part of this time can’t be exported'), findsOneWidget);
      expect(
        find.text(
          'Part of this time is on “Yard disk”, which is not '
          'connected. Export what can be read?',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Export the rest'));
      await tester.pumpAndSettle();
      expect(await asked, isTrue);
      asked = askExportTheRest(ctx, e);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(await asked, isFalse);
    });
  });

  group('models', () {
    test('the system info has the disks and where each camera records', () {
      final s = SystemInfo.fromJson({
        'version': '0.22.0',
        'disk': {'total': 10, 'free': 5},
        'cameras': [
          {
            'camera_id': 1,
            'name': 'Gate',
            'bytes': 5,
            'records_on': {'hi': 2, 'lo': 0},
          },
        ],
        'disks': [
          {'id': 1, 'label': 'Disk 1', 'state': 'ok', 'takes_recordings': true},
        ],
      });
      expect(s.cameras.single.recordsOn, {'hi': 2});
      expect(s.disks?.single.label, 'Disk 1');
      expect(SystemInfo.fromJson(const {}).disks, isNull);
    });

    test('media info: recordings and live video fall back to available', () {
      final old = MediaInfo.fromJson(const {'available': true});
      expect(old.recordingsAvailable, isTrue);
      expect(old.liveAvailable, isTrue);
      final now = MediaInfo.fromJson(const {
        'available': false,
        'recordings_available': true,
        'live_available': false,
      });
      expect(now.recordingsAvailable, isTrue);
      expect(now.liveAvailable, isFalse);
    });

    test('the health overview has each disk', () {
      final s = HealthStorage.fromJson({
        'available': true,
        'not_recording': 2,
        'disks': [
          {
            'id': 2,
            'label': 'Yard disk',
            'state': 'offline',
            'reason': 'missing_folder',
            'total': null,
            'recordings_bytes': 9,
          },
        ],
      });
      expect(s.notRecording, 2);
      expect(s.disks?.single.state, 'offline');
      expect(s.disks?.single.total, isNull);
      expect(HealthStorage.fromJson(const {}).disks, isNull);
    });
  });

  test('disk events tell open pages', () async {
    final board = Board(FakeSource());
    addTearDown(board.dispose);
    final was = board.storageVersion;
    board.apply(VmsEvent(id: 'a', type: 'storage.disks', at: DateTime.now()));
    board.apply(VmsEvent(id: 'b', type: 'storage.pruned', at: DateTime.now()));
    expect(board.storageVersion, was + 2);
  });

  group('System health', () {
    Future<List<String>> pump(WidgetTester tester, FakeHealth src) async {
      setSize(tester, const Size(1300, 1600));
      final board = Board(FakeSource());
      addTearDown(board.dispose);
      final watch = HealthWatch(src, board);
      addTearDown(watch.dispose);
      final opened = <String>[];
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: HealthPage(
            watch: watch,
            openRecordingDisks: (_) => opened.add('disks'),
          ),
        ),
      );
      await tester.pumpAndSettle();
      return opened;
    }

    testWidgets('a storage problem opens Recording disks', (tester) async {
      final json = overviewJson(
        problems: [
          problem(
            'storage.disk_offline:2',
            'critical',
            'storage',
            '“Yard disk” is not connected',
          ),
        ],
      );
      (json['storage'] as Map<String, dynamic>)['disks'] = [
        {
          'id': 1,
          'label': 'Disk 1',
          'state': 'ok',
          'total': 4 * _tb,
          'free': 52000000000,
        },
        {'id': 2, 'label': 'Yard disk', 'state': 'offline'},
      ];
      final src = FakeHealth()..answer = json;
      final opened = await pump(tester, src);
      expect(find.text('Disk 1 — 52 GB free of 4.0 TB'), findsOneWidget);
      expect(find.text('Yard disk'), findsOneWidget);
      expect(find.text('Not connected'), findsWidgets);
      // One on the problem, one on the Storage card.
      expect(find.text('Open recording disks'), findsNWidgets(2));
      await tester.tap(find.text('Open recording disks').first);
      expect(opened, ['disks']);
    });
  });
}
