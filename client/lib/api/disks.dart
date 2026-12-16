/// Recording disks: the folders on the server's disks that recordings are
/// spread over, for admins (servers from 0.22). Also what recorded-video
/// lists and exports say about a disk that is not connected, for everyone.
library;

import 'client.dart' show ApiException;
import 'models.dart' show Bookmark, RecordingSpan, Volume;

int _int(Object? v) => v is num ? v.toInt() : 0;

int? _intOrNull(Object? v) => v is num ? v.toInt() : null;

String _text(Object? v) => v is String ? v : '';

bool _bool(Object? v) => v is bool && v;

DateTime? _time(Object? v) =>
    v is String ? DateTime.tryParse(v)?.toLocal() : null;

/// How a recording disk is doing.
enum DiskState {
  ok,
  full,
  draining,
  offline,
  noAccess,
  error,

  /// A state from a newer server.
  unknown;

  static DiskState parse(Object? v) => switch (v) {
    'ok' => ok,
    'full' => full,
    'draining' => draining,
    'offline' => offline,
    'no_access' => noAccess,
    'error' => error,
    _ => unknown,
  };
}

/// Why a disk is in its state.
enum DiskReason {
  none,
  missingFolder,
  missingMarker,
  wrongDisk,
  readOnly,
  ioError,
  notAnswering,
  writeErrors,
  link,
  noAccess,
  full,
  noSpace,
  quota,

  /// A reason from a newer server.
  unknown;

  static DiskReason parse(Object? v) => switch (v) {
    null || '' => none,
    'missing_folder' => missingFolder,
    'missing_marker' => missingMarker,
    'wrong_disk' => wrongDisk,
    'read_only' => readOnly,
    'io_error' => ioError,
    'not_answering' => notAnswering,
    'write_errors' => writeErrors,
    'link' => link,
    'no_access' => noAccess,
    'full' => full,
    'no_space' => noSpace,
    'quota' => quota,
    _ => unknown,
  };
}

/// What to do so the server can write to a disk's folder: a command to
/// run as an administrator on the server, mount options, or rights to
/// give on a network share.
class DiskGrant {
  const DiskGrant({required this.kind, this.text = '', this.command = ''});

  /// `command`, `mount` or `share`.
  final String kind;
  final String text;

  /// The line to copy: a command, or a mount line; may be empty for
  /// `share`.
  final String command;

  static DiskGrant? fromJson(Object? v) => v is Map
      ? DiskGrant(
          kind: _text(v['kind']),
          text: _text(v['text']),
          command: _text(v['command']),
        )
      : null;
}

/// One recording disk: a folder on a disk the server records into.
class RecordingDisk {
  const RecordingDisk({
    required this.id,
    required this.label,
    this.path = '',
    this.mode = 'record',
    this.state = DiskState.ok,
    this.reason = DiskReason.none,
    this.stateSince,
    this.detail = '',
    this.takesRecordings = true,
    this.first = false,
    this.fixed = false,
    this.inUse = false,
    this.retired = false,
    this.network = false,
    this.fsType = '',
    this.total,
    this.free,
    this.reserve = 0,
    this.reserveSet = false,
    this.recordingsBytes = 0,
    this.streams = 0,
    this.cameras = 0,
    this.away = 0,
    this.stopped = 0,
    this.oldest,
    this.newest,
    this.emptyBy,
    this.unstable = false,
    this.barredUntil,
    this.sharesSpaceWith = const [],
    this.checkedAt,
    this.offlineSince,
    this.grant,
    this.addedAt,
    this.addedBy = '',
  });

  final int id;
  final String label, path;

  /// `record`, or `drain` when it takes no new recordings.
  final String mode;
  final DiskState state;
  final DiskReason reason;
  final DateTime? stateSince;
  final String detail;
  final bool takesRecordings;

  /// The server's first disk, or the one chosen at setup.
  final bool first;

  /// The service's `-recordings` setting names it, so it can't be removed
  /// here.
  final bool fixed;

  /// The folder the server was told to record into.
  final bool inUse;

  /// A folder recorded into before the recordings folder changed: it
  /// takes nothing until an admin lets it.
  final bool retired;
  final bool network;
  final String fsType;

  /// Null while the disk is not connected or not answering.
  final int? total, free;

  /// The free space kept on it; [reserveSet] when it is its own rather
  /// than the server's.
  final int reserve;
  final bool reserveSet;
  final int recordingsBytes;

  /// The camera streams, and cameras, recording onto it now.
  final int streams, cameras;

  /// The cameras that would record onto it but record on another disk
  /// ([away]), or nowhere because no other disk can take them
  /// ([stopped]); servers from 0.22.
  final int away, stopped;
  final DateTime? oldest, newest;

  /// About when a disk that takes no new recordings is empty; null when
  /// a camera keeps video until the space is needed.
  final DateTime? emptyBy;
  final bool unstable;

  /// When a disk barred for write errors takes recordings again.
  final DateTime? barredUntil;
  final List<int> sharesSpaceWith;
  final DateTime? checkedAt, offlineSince;
  final DiskGrant? grant;
  final DateTime? addedAt;
  final String addedBy;

  bool get draining => mode == 'drain';

  factory RecordingDisk.fromJson(Map<String, dynamic> j) => RecordingDisk(
    id: _int(j['id']),
    label: _text(j['label']),
    path: _text(j['path']),
    mode: _text(j['mode']).isEmpty ? 'record' : _text(j['mode']),
    state: DiskState.parse(j['state']),
    reason: DiskReason.parse(j['reason']),
    stateSince: _time(j['state_since']),
    detail: _text(j['detail']),
    takesRecordings: _bool(j['takes_recordings']),
    first: _bool(j['first']),
    fixed: _bool(j['fixed']),
    inUse: _bool(j['in_use']),
    retired: _bool(j['retired']),
    network: _bool(j['network']),
    fsType: _text(j['fs_type']),
    total: _intOrNull(j['total']),
    free: _intOrNull(j['free']),
    reserve: _int(j['reserve']),
    reserveSet: _bool(j['reserve_set']),
    recordingsBytes: _int(j['recordings_bytes']),
    streams: _int(j['streams']),
    cameras: _int(j['cameras']),
    away: _int(j['away']),
    stopped: _int(j['stopped']),
    oldest: _time(j['oldest']),
    newest: _time(j['newest']),
    emptyBy: _time(j['empty_by']),
    unstable: _bool(j['unstable']),
    barredUntil: _time(j['barred_until']),
    sharesSpaceWith: [
      if (j['shares_space_with'] case final List l)
        for (final v in l)
          if (v is num) v.toInt(),
    ],
    checkedAt: _time(j['checked_at']),
    offlineSince: _time(j['offline_since']),
    grant: DiskGrant.fromJson(j['grant']),
    addedAt: _time(j['added_at']),
    addedBy: _text(j['added_by']),
  );
}

/// All the disks that take recordings, together.
class RecordingPool {
  const RecordingPool({
    this.total = 0,
    this.free = 0,
    this.reserve = 0,
    this.recordingsBytes = 0,
    this.perDay = 0,
    this.daysHeld,
    this.retentionTargetDays = 0,
    this.retentionMet = true,
    this.taking = 0,
    this.notRecording = 0,
    this.full = false,
  });

  final int total, free, reserve, recordingsBytes, perDay;

  /// About how many days the disks hold at today's rate; null until there
  /// is a rate.
  final int? daysHeld;
  final int retentionTargetDays;
  final bool retentionMet;

  /// How many disks take recordings, and how many cameras are not
  /// recording for want of one.
  final int taking, notRecording;

  /// Every disk that takes recordings is full.
  final bool full;

  factory RecordingPool.fromJson(Map<String, dynamic> j) => RecordingPool(
    total: _int(j['total']),
    free: _int(j['free']),
    reserve: _int(j['reserve']),
    recordingsBytes: _int(j['recordings_bytes']),
    perDay: _int(j['per_day']),
    daysHeld: _intOrNull(j['days_held_estimate']),
    retentionTargetDays: _int(j['retention_target_days']),
    retentionMet: j['retention_met'] is bool
        ? j['retention_met'] as bool
        : true,
    taking: _int(j['taking']),
    notRecording: _int(j['not_recording']),
    full: _bool(j['full']),
  );
}

/// The recording disks and their pool.
class RecordingDisks {
  const RecordingDisks({
    this.disks = const [],
    this.pool = const RecordingPool(),
  });

  final List<RecordingDisk> disks;
  final RecordingPool pool;

  factory RecordingDisks.fromJson(Map<String, dynamic> j) => RecordingDisks(
    disks: [
      if (j['disks'] case final List l)
        for (final d in l)
          if (d is Map) RecordingDisk.fromJson(d.cast<String, dynamic>()),
    ],
    pool: RecordingPool.fromJson(
      j['pool'] is Map ? (j['pool'] as Map).cast<String, dynamic>() : const {},
    ),
  );
}

/// An incident that holds video on a disk.
typedef DiskIncident = ({int id, String title, String status});

/// One disk, with the bookmarks and incidents that have video on it.
class RecordingDiskDetail {
  const RecordingDiskDetail({
    required this.disk,
    this.bookmarks = const [],
    this.incidents = const [],
  });

  final RecordingDisk disk;
  final List<Bookmark> bookmarks;
  final List<DiskIncident> incidents;

  factory RecordingDiskDetail.fromJson(Map<String, dynamic> j) =>
      RecordingDiskDetail(
        disk: RecordingDisk.fromJson(j),
        bookmarks: [
          if (j['bookmarks'] case final List l)
            for (final b in l)
              if (b is Map) Bookmark.fromJson(b.cast<String, dynamic>()),
        ],
        incidents: [
          if (j['incidents'] case final List l)
            for (final i in l)
              if (i is Map)
                (
                  id: _int(i['id']),
                  title: _text(i['title']),
                  status: _text(i['status']),
                ),
        ],
      );
}

/// A volume of the server, for adding a disk: [diskId] is the recording
/// disk on it (0 for none).
class DiskVolume {
  const DiskVolume({
    required this.volume,
    this.diskId = 0,
    this.fsType = '',
    this.network = false,
    this.mountWarning = '',
  });

  final Volume volume;
  final int diskId;
  final String fsType;
  final bool network;

  /// Why it may not be there when the server starts: `desktop`,
  /// `macos_login` or `network`; empty for none.
  final String mountWarning;

  factory DiskVolume.fromJson(Map<String, dynamic> j) => DiskVolume(
    volume: Volume.fromJson(j),
    diskId: _int(j['disk_id']),
    fsType: _text(j['fs_type']),
    network: _bool(j['network']),
    mountWarning: _text(j['mount_warning']),
  );
}

/// What adding a disk did: [status] 201 (added and ready), 202 (saved,
/// waiting for access: [RecordingDisk.grant] says what to do) or 200 (a
/// listed disk found at a new folder and moved there).
typedef DiskAdded = ({int status, RecordingDisk disk});

/// What removing a disk left in its folder.
typedef DiskRemoved = ({
  int id,
  String label,
  String path,
  int recordingsBytes,
  DateTime? oldest,
  DateTime? newest,
});

/// A change to a recording disk the server refused, with its [code]:
/// `bad_path` (with [why]), `nested`, `same_disk`, `not_empty`, `foreign`
/// (with [server]), `already_added`, `belongs_to`, `last_disk`, `fixed` or
/// `not_connected`. [diskId] is the listed disk it clashes with.
class DiskRefused extends ApiException {
  const DiskRefused(
    super.statusCode,
    super.message, {
    required this.code,
    this.why = '',
    this.diskId = 0,
    this.server = '',
  });

  final String code, why, server;
  final int diskId;

  /// The refusal in [json], or null when it is not one.
  static DiskRefused? fromJson(int status, Object? json) {
    if (json is! Map || json['code'] is! String) return null;
    return DiskRefused(
      status,
      _text(json['error']),
      code: json['code'] as String,
      why: _text(json['why']),
      diskId: _int(json['disk_id']),
      server: _text(json['server']),
    );
  }
}

/// The recording disks, for admins. Servers before 0.22 have none (see
/// `olderServer`).
abstract interface class RecordingDiskSource {
  Future<RecordingDisks> recordingDisks();
  Future<RecordingDiskDetail> recordingDisk(int id);
  Future<List<DiskVolume>> recordingDiskVolumes();

  // Adding always needs the admin's password again, as do keeping more
  // free space, using a folder as it is and removing a disk that holds
  // recordings: [PasswordRequired] says so; run them with withIdentity.
  // Refusals throw [DiskRefused].

  Future<DiskAdded> addRecordingDisk(
    String path, {
    String label = '',
    double? reserveGb,
    bool adopt = false,
    String confirmPassword = '',
    String confirmCode = '',
  });

  /// Changes a disk: [mode] `record` or `drain`; [setReserve] with
  /// [reserveGb] (null: the server's own) sets the free space kept.
  Future<RecordingDisk> updateRecordingDisk(
    int id, {
    String? label,
    String? mode,
    bool setReserve = false,
    double? reserveGb,
    bool useFound = false,
    String confirmPassword = '',
    String confirmCode = '',
  });

  Future<DiskRemoved> removeRecordingDisk(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  });
}

/// A disk that may hold part of the recordings asked for but can't be
/// read now, from the `Amax-Unavailable` header: [from] and [to] are its
/// known span, null when not known.
class UnavailableDisk {
  const UnavailableDisk(this.diskId, {this.from, this.to});

  final int diskId;
  final DateTime? from, to;

  @override
  bool operator ==(Object other) =>
      other is UnavailableDisk &&
      other.diskId == diskId &&
      other.from == from &&
      other.to == to;

  @override
  int get hashCode => Object.hash(diskId, from, to);
}

/// The recordings of a stream in a time range, with the disks that may
/// hold more of it but can't be read now, and how many recordings could
/// not be read.
class RecordingList {
  const RecordingList(
    this.spans, {
    this.unavailable = const [],
    this.skipped = 0,
  });

  final List<RecordingSpan> spans;
  final List<UnavailableDisk> unavailable;
  final int skipped;
}

/// Reads an `Amax-Unavailable` header: "2;from=…;to=…, 3".
List<UnavailableDisk> parseUnavailable(String? header) {
  if (header == null || header.trim().isEmpty) return const [];
  final out = <UnavailableDisk>[];
  for (final part in header.split(',')) {
    final fields = part.trim().split(';');
    final id = int.tryParse(fields.first.trim());
    if (id == null) continue;
    DateTime? from, to;
    for (final f in fields.skip(1)) {
      final (k, v) = switch (f.trim().split('=')) {
        [final k, final v] => (k.trim(), v.trim()),
        _ => ('', ''),
      };
      if (k == 'from') from = DateTime.tryParse(v)?.toUtc();
      if (k == 'to') to = DateTime.tryParse(v)?.toUtc();
    }
    out.add(UnavailableDisk(id, from: from, to: to));
  }
  return out;
}

/// What the timeline shades "Disk not connected": the spans of
/// [unavailable] disks, up to [now] when one has no end, within [from] to
/// [to]. Disks with no known start are left out: when they hold video is
/// not known.
List<(DateTime, DateTime)> unavailableSpans(
  List<UnavailableDisk> unavailable,
  DateTime from,
  DateTime to, {
  required DateTime now,
}) {
  final out = <(DateTime, DateTime)>[];
  for (final u in unavailable) {
    final a = u.from;
    if (a == null) continue;
    var b = u.to ?? now;
    var s = a.isBefore(from) ? from : a;
    if (b.isAfter(to)) b = to;
    if (!b.isAfter(s)) continue;
    out.add((s, b));
  }
  out.sort((x, y) => x.$1.compareTo(y.$1));
  return out;
}

/// What an exported clip covers, from its trailers (servers from 0.21):
/// where it starts and ends, and the gaps in it (at most 40, with
/// [moreGaps] more).
class ClipCoverage {
  const ClipCoverage({
    this.start,
    this.end,
    this.gaps = const [],
    this.moreGaps = 0,
  });

  final DateTime? start, end;
  final List<(DateTime, DateTime)> gaps;
  final int moreGaps;

  /// Reads the trailers, by lower-case name.
  factory ClipCoverage.fromTrailers(Map<String, String> t) {
    final gaps = <(DateTime, DateTime)>[];
    for (final g in (t['amax-gaps'] ?? '').split(',')) {
      final ends = g.trim().split('/');
      if (ends.length != 2) continue;
      final a = DateTime.tryParse(ends[0]), b = DateTime.tryParse(ends[1]);
      if (a != null && b != null) gaps.add((a.toUtc(), b.toUtc()));
    }
    return ClipCoverage(
      start: DateTime.tryParse(t['amax-clip-start'] ?? '')?.toUtc(),
      end: DateTime.tryParse(t['amax-clip-end'] ?? '')?.toUtc(),
      gaps: gaps,
      moreGaps: int.tryParse(t['amax-gaps-more'] ?? '') ?? 0,
    );
  }
}

/// An export refused because part of the time is on a disk that is not
/// connected (409 `disk_unavailable`): ask again with `partial` to export
/// the rest.
class DiskUnavailable extends ApiException {
  const DiskUnavailable(
    super.statusCode,
    super.message, {
    this.disks = const [],
  });

  /// The disks, with their labels and the part of the time they hold.
  final List<({int id, String label, DateTime? from, DateTime? to})> disks;

  static DiskUnavailable? fromJson(int status, Object? json) {
    if (json is! Map || json['code'] != 'disk_unavailable') return null;
    return DiskUnavailable(
      status,
      _text(json['error']),
      disks: [
        if (json['disks'] case final List l)
          for (final d in l)
            if (d is Map)
              (
                id: _int(d['id']),
                label: _text(d['label']),
                from: _time(d['from']),
                to: _time(d['to']),
              ),
      ],
    );
  }
}
