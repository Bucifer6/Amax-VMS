import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/disks.dart';
import 'package:flutter_test/flutter_test.dart';

const _fingerprint =
    '4dfb70144de2d8426db3e500d194b1f7e2a5a7b727b4138fa5767b1192a2c50a';

Map<String, dynamic> _disk(int id, String label, {String state = 'ok'}) => {
  'id': id,
  'label': label,
  'path': '/mnt/video$id/amaxvms',
  'mode': 'record',
  'state': state,
  'reason': state == 'offline' ? 'missing_folder' : '',
  'takes_recordings': state == 'ok',
  'total': 4000000000000,
  'free': 1000000000000,
  'reserve': 50000000000,
  'recordings_bytes': 2500000000000,
  'streams': 3,
  'cameras': 2,
  'oldest': '2026-11-15T08:00:00Z',
};

/// What the fake server was asked: method, path, query, headers, body.
final _asked =
    <
      ({
        String method,
        String path,
        String query,
        HttpHeaders headers,
        Object? body,
      })
    >[];

Future<HttpServer> _server() async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await HttpServer.bindSecure(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  server.listen((req) async {
    final text = await utf8.decodeStream(req);
    final body = text.isEmpty ? null : jsonDecode(text);
    _asked.add((
      method: req.method,
      path: req.uri.path,
      query: req.uri.query,
      headers: req.headers,
      body: body,
    ));
    final res = req.response;
    void json(int status, Object v) {
      res.statusCode = status;
      res.headers.contentType = ContentType.json;
      res.write(jsonEncode(v));
    }

    switch ('${req.method} ${req.uri.path}') {
      case 'GET /api/v1/recording-disks':
        json(200, {
          'disks': [
            _disk(1, 'Disk 1'),
            _disk(2, 'Yard disk', state: 'offline'),
          ],
          'pool': {
            'total': 4000000000000,
            'free': 1000000000000,
            'recordings_bytes': 2500000000000,
            'days_held_estimate': 41,
            'retention_target_days': 30,
            'retention_met': true,
            'taking': 1,
            'not_recording': 2,
            'full': false,
          },
        });
      case 'GET /api/v1/recording-disks/volumes':
        json(200, {
          'volumes': [
            {
              'path': '/',
              'total': 500000000000,
              'free': 100000000000,
              'system': true,
              'disk_id': 1,
            },
            {
              'path': '/mnt/video2',
              'label': 'Video 2',
              'total': 8000000000000,
              'free': 7900000000000,
              'folder': '/mnt/video2/amaxvms',
              'fs_type': 'ext4',
              'mount_warning': 'desktop',
            },
          ],
        });
      case 'GET /api/v1/recording-disks/2':
        json(200, {
          ..._disk(2, 'Yard disk'),
          'bookmarks': [
            {'id': 4, 'camera_id': 1, 'start': '2026-12-01T10:00:00Z'},
          ],
          'incidents': [
            {'id': 9, 'title': 'Break-in', 'status': 'open'},
          ],
        });
      case 'POST /api/v1/recording-disks':
        final b = body as Map;
        if (req.headers.value('X-Confirm-Password') == null) {
          json(403, {
            'error': 'enter your password to add a recording disk',
            'password_required': true,
          });
        } else if (b['path'] == '/foreign' && b['adopt'] != true) {
          json(409, {
            'error': 'the folder holds recordings from another server',
            'code': 'foreign',
            'server': 'srv-2',
          });
        } else if (b['path'] == '/nested') {
          json(409, {
            'error': 'the folder is inside another disk',
            'code': 'nested',
            'disk_id': 1,
          });
        } else if (b['path'] == '/grant') {
          json(202, {
            ..._disk(3, 'Disk 3', state: 'no_access'),
            'grant': {
              'kind': 'command',
              'text': 'Give access',
              'command':
                  'icacls "E:\\Amax" /grant "NT SERVICE\\AmaxVMS":(OI)(CI)M',
            },
          });
        } else if (b['path'] == '/moved') {
          json(200, _disk(2, 'Yard disk'));
        } else {
          json(201, _disk(3, 'Disk 3'));
        }
      case 'PATCH /api/v1/recording-disks/2':
        json(200, _disk(2, 'Yard disk'));
      case 'DELETE /api/v1/recording-disks/2':
        json(200, {
          'id': 2,
          'label': 'Yard disk',
          'path': '/mnt/video2/amaxvms',
          'recordings_bytes': 12,
          'oldest': '2026-11-15T08:00:00Z',
          'newest': '2026-12-01T08:00:00Z',
        });
      case 'DELETE /api/v1/recording-disks/1':
        json(409, {
          'error': 'no other disk can take its recordings',
          'code': 'last_disk',
          'disk_id': 1,
        });
      case 'GET /list':
        res.headers.set(
          'Amax-Unavailable',
          '2;from=2026-12-10T08:00:00Z;to=2026-12-10T10:00:00Z, 3',
        );
        res.headers.set('Amax-Skipped', '4');
        if (req.uri.queryParameters['path'] == 'cam_1_hi') {
          json(200, [
            {'start': '2026-12-10T11:00:00Z', 'duration': 60.0},
          ]);
        } else {
          res.statusCode = 404;
        }
      default:
        // An older server: "404 page not found", not JSON.
        res.statusCode = 404;
        res.headers.contentType = ContentType.text;
        res.write('404 page not found');
    }
    await res.close();
  });
  return server;
}

/// A clip answer with the trailers a server from 0.21 sends after it.
String _clip(String body) {
  final b = StringBuffer(
    'HTTP/1.1 200 OK\r\nContent-Type: video/mp4\r\n'
    'Transfer-Encoding: chunked\r\n'
    'Trailer: Amax-Clip-Start, Amax-Clip-End, Amax-Gaps\r\n\r\n',
  );
  b.write('${body.length.toRadixString(16)}\r\n$body\r\n0\r\n');
  b.write('Amax-Clip-Start: 2026-12-10T09:00:10Z\r\n');
  b.write('Amax-Clip-End: 2026-12-10T09:01:00Z\r\n');
  b.write(
    'Amax-Gaps: 2026-12-10T09:00:20Z/2026-12-10T09:00:30Z,'
    '2026-12-10T09:00:40Z/2026-12-10T09:00:45Z\r\n',
  );
  b.write('Amax-Gaps-More: 3\r\n\r\n');
  return b.toString();
}

const _refusal =
    '{"error":"part of this time is on Yard disk, which is not connected",'
    '"code":"disk_unavailable","disks":[{"id":2,"label":"Yard disk",'
    '"from":"2026-12-10T08:00:00Z","to":"2026-12-10T10:00:00Z"}]}';

/// A raw TLS server for exports, which need trailers: a request without
/// `partial=1` is refused with 409 `disk_unavailable`.
Future<SecureServerSocket> _exportServer(List<String> seen) async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await SecureServerSocket.bind(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  server.listen((s) {
    final head = <int>[];
    var answered = false;
    s.listen((d) async {
      if (answered) return;
      head.addAll(d);
      final text = latin1.decode(head);
      if (!text.contains('\r\n\r\n')) return;
      answered = true;
      final line = text.split('\r\n').first;
      seen.add(line);
      s.add(
        latin1.encode(
          line.contains('partial=1')
              ? _clip('clip-bytes')
              : 'HTTP/1.1 409 Conflict\r\nContent-Type: application/json\r\n'
                    'Content-Length: ${utf8.encode(_refusal).length}\r\n\r\n'
                    '$_refusal',
        ),
      );
      await s.flush();
      await s.close();
    }, onError: (_) {});
  });
  return server;
}

class _Collect implements IOSink {
  final bytes = <int>[];
  @override
  void add(List<int> data) => bytes.addAll(data);
  @override
  Future<void> flush() async {}
  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

void main() {
  late HttpServer server;
  late ApiClient c;

  setUpAll(() async => server = await _server());
  tearDownAll(() => server.close(force: true));

  setUp(() {
    _asked.clear();
    c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: _fingerprint,
    )..token = 't0k';
  });
  tearDown(() => c.close());

  test('reads the disks and their pool', () async {
    final got = await c.recordingDisks();
    expect(got.disks.map((d) => d.label), ['Disk 1', 'Yard disk']);
    final yard = got.disks[1];
    expect(yard.state, DiskState.offline);
    expect(yard.reason, DiskReason.missingFolder);
    expect(yard.takesRecordings, isFalse);
    expect(got.disks[0].oldest?.toUtc(), DateTime.utc(2026, 11, 15, 8));
    expect(got.pool.daysHeld, 41);
    expect(got.pool.taking, 1);
    expect(got.pool.notRecording, 2);
  });

  test('reads one disk with its bookmarks and incidents', () async {
    final got = await c.recordingDisk(2);
    expect(got.disk.label, 'Yard disk');
    expect(got.bookmarks.single.id, 4);
    expect(got.incidents.single, (id: 9, title: 'Break-in', status: 'open'));
  });

  test('reads the volumes, with the disk on each', () async {
    final got = await c.recordingDiskVolumes();
    expect(got.map((v) => v.diskId), [1, 0]);
    expect(got[0].volume.system, isTrue);
    expect(got[1].volume.folder, '/mnt/video2/amaxvms');
    expect(got[1].fsType, 'ext4');
    expect(got[1].mountWarning, 'desktop');
  });

  test('adding asks for the password, then says what happened', () async {
    await expectLater(
      c.addRecordingDisk('/mnt/x'),
      throwsA(isA<PasswordRequired>()),
    );
    final added = await c.addRecordingDisk(
      '/mnt/x',
      label: ' Front ',
      reserveGb: 20,
      confirmPassword: 'right',
    );
    expect(added.status, 201);
    expect(added.disk.id, 3);
    expect(_asked.last.body, {
      'path': '/mnt/x',
      'label': 'Front',
      'reserve_gb': 20,
    });
    expect(
      _asked.last.headers.value('X-Confirm-Password'),
      base64Url.encode(utf8.encode('right')),
    );

    final waiting = await c.addRecordingDisk('/grant', confirmPassword: 'p');
    expect(waiting.status, 202);
    expect(waiting.disk.state, DiskState.noAccess);
    expect(waiting.disk.grant?.kind, 'command');
    expect(waiting.disk.grant?.command, startsWith('icacls'));

    final moved = await c.addRecordingDisk('/moved', confirmPassword: 'p');
    expect(moved.status, 200);
    expect(moved.disk.id, 2);
  });

  test('refusals carry their code, and adopt adds the folder anyway', () async {
    await expectLater(
      c.addRecordingDisk('/foreign', confirmPassword: 'p'),
      throwsA(
        isA<DiskRefused>()
            .having((e) => e.code, 'code', 'foreign')
            .having((e) => e.server, 'server', 'srv-2')
            .having((e) => e.statusCode, 'status', 409),
      ),
    );
    final added = await c.addRecordingDisk(
      '/foreign',
      adopt: true,
      confirmPassword: 'p',
    );
    expect(added.status, 201);
    expect((_asked.last.body as Map)['adopt'], isTrue);
    await expectLater(
      c.addRecordingDisk('/nested', confirmPassword: 'p'),
      throwsA(
        isA<DiskRefused>()
            .having((e) => e.code, 'code', 'nested')
            .having((e) => e.diskId, 'disk', 1),
      ),
    );
    await expectLater(
      c.removeRecordingDisk(1),
      throwsA(isA<DiskRefused>().having((e) => e.code, 'code', 'last_disk')),
    );
  });

  test('changes send only what changes', () async {
    await c.updateRecordingDisk(2, mode: 'drain');
    expect(_asked.last.body, {'mode': 'drain'});
    await c.updateRecordingDisk(2, label: 'Gate disk');
    expect(_asked.last.body, {'label': 'Gate disk'});
    await c.updateRecordingDisk(
      2,
      setReserve: true,
      reserveGb: 80,
      confirmPassword: 'p',
    );
    expect(_asked.last.body, {'reserve_gb': 80});
    // Null is the server's own free space.
    await c.updateRecordingDisk(2, setReserve: true);
    expect(_asked.last.body, {'reserve_gb': null});
    await c.updateRecordingDisk(2, useFound: true, confirmPassword: 'p');
    expect(_asked.last.body, {'use_found': true});
  });

  test('removing says what stays in the folder', () async {
    final gone = await c.removeRecordingDisk(2, confirmPassword: 'p');
    expect(gone.label, 'Yard disk');
    expect(gone.path, '/mnt/video2/amaxvms');
    expect(gone.recordingsBytes, 12);
    expect(gone.newest, DateTime.utc(2026, 12, 1, 8).toLocal());
  });

  test('a server before 0.22 has no disks', () async {
    await expectLater(
      c.recordingDisk(9),
      throwsA(predicate<Object>(olderServer, 'an older server')),
    );
  });

  test('the recordings list says which disks are not connected', () async {
    final port = server.port;
    final got = await c.recordingList(
      port,
      'cam_1_hi',
      DateTime.utc(2026, 12, 10),
      DateTime.utc(2026, 12, 11),
    );
    expect(got.spans, hasLength(1));
    expect(got.skipped, 4);
    expect(got.unavailable, [
      UnavailableDisk(
        2,
        from: DateTime.utc(2026, 12, 10, 8),
        to: DateTime.utc(2026, 12, 10, 10),
      ),
      const UnavailableDisk(3),
    ]);
    // Nothing that can be read now still says where the rest is.
    final none = await c.recordingList(
      port,
      'cam_2_hi',
      DateTime.utc(2026, 12, 10),
      DateTime.utc(2026, 12, 11),
    );
    expect(none.spans, isEmpty);
    expect(none.unavailable.map((u) => u.diskId), [2, 3]);
  });

  group('exports with a disk not connected', () {
    late SecureServerSocket raw;
    final seen = <String>[];

    setUpAll(() async => raw = await _exportServer(seen));
    tearDownAll(() => raw.close());

    test('are refused, then the rest is exported with its gaps', () async {
      final e = ApiClient(
        Uri.parse('https://127.0.0.1:${raw.port}'),
        pinnedFingerprint: _fingerprint,
      )..token = 't0k';
      addTearDown(e.close);
      final from = DateTime.utc(2026, 12, 10, 9);
      final to = DateTime.utc(2026, 12, 10, 9, 1);
      await expectLater(
        e.exportClip(1, from, to, _Collect()),
        throwsA(
          isA<DiskUnavailable>()
              .having((x) => x.statusCode, 'status', 409)
              .having((x) => x.disks.single.label, 'label', 'Yard disk')
              .having(
                (x) => x.disks.single.from?.toUtc(),
                'from',
                DateTime.utc(2026, 12, 10, 8),
              ),
        ),
      );
      expect(seen.last, isNot(contains('partial')));
      ClipCoverage? got;
      final out = _Collect();
      await e.exportClip(
        1,
        from,
        to,
        out,
        partial: true,
        onCoverage: (c) => got = c,
      );
      expect(seen.last, contains('partial=1'));
      expect(utf8.decode(out.bytes), 'clip-bytes');
      expect(got?.start, DateTime.utc(2026, 12, 10, 9, 0, 10));
      expect(got?.end, DateTime.utc(2026, 12, 10, 9, 1));
      expect(got?.gaps, [
        (
          DateTime.utc(2026, 12, 10, 9, 0, 20),
          DateTime.utc(2026, 12, 10, 9, 0, 30),
        ),
        (
          DateTime.utc(2026, 12, 10, 9, 0, 40),
          DateTime.utc(2026, 12, 10, 9, 0, 45),
        ),
      ]);
      expect(got?.moreGaps, 3);
    });
  });
}
