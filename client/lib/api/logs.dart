/// The site logs: what happened to the server and its devices, with what
/// users did, searched and paged. Servers from 0.22 keep them; older ones
/// answer 404 (see [olderServer]).
library;

import 'client.dart' show CsvFile;

/// What an entry is about: its type, and what the app calls it.
const logTypes = <(String, String)>[
  ('server', 'Server'),
  ('device', 'Cameras and devices'),
  ('user', 'Users'),
  ('access', 'Access control'),
];

/// How serious an entry is, from least to most.
enum LogSeverity {
  info('info', 'Information'),
  warning('warning', 'Warning'),
  error('error', 'Error');

  const LogSeverity(this.code, this.label);

  /// The server's word for it.
  final String code;

  /// What the app calls it.
  final String label;

  /// The severity the server calls [code]; information when unknown.
  static LogSeverity of(String code) => switch (code) {
    'error' => error,
    'warning' => warning,
    _ => info,
  };
}

/// One source to see: every source of a [kind] (server, disk,
/// integration, camera, access_system or user), or one of them, by [id],
/// or a user by [name].
class LogSourcePick {
  const LogSourcePick(this.kind, {this.id = 0, this.name = ''});

  final String kind;
  final int id;
  final String name;

  /// As the server reads it: "camera", "camera:3" or "user:sam".
  String get param => name.isNotEmpty
      ? '$kind:$name'
      : id > 0
      ? '$kind:$id'
      : kind;

  /// Whether it picks every source of its kind.
  bool get wholeKind => id <= 0 && name.isEmpty;

  @override
  bool operator ==(Object other) =>
      other is LogSourcePick &&
      other.kind == kind &&
      other.id == id &&
      other.name.toLowerCase() == name.toLowerCase();

  @override
  int get hashCode => Object.hash(kind, id, name.toLowerCase());
}

/// Which entries to show; empty fields don't narrow it.
class LogQuery {
  const LogQuery({
    this.types = const {},
    this.severities = const {},
    this.sources = const {},
    this.text = '',
    this.from,
    this.to,
  });

  /// Types to show (see [logTypes]); empty shows all.
  final Set<String> types;
  final Set<LogSeverity> severities;
  final Set<LogSourcePick> sources;

  /// Text in the message, source or code.
  final String text;

  /// Entries at or after [from] and before [to].
  final DateTime? from, to;

  /// The longest text the server takes, and the most sources.
  static const maxText = 200, maxSources = 500;

  bool get isEmpty =>
      types.isEmpty &&
      severities.isEmpty &&
      sources.isEmpty &&
      text.trim().isEmpty &&
      from == null &&
      to == null;

  /// What is wrong with the filters, in words, or null when the server
  /// will take them.
  String? get problem {
    if (text.trim().length > maxText) {
      return 'Search for at most $maxText characters.';
    }
    if (sources.length > maxSources) {
      return 'Pick at most $maxSources sources.';
    }
    final a = from, b = to;
    if (a != null && b != null && !a.isBefore(b)) {
      return 'The start of the time must be before its end.';
    }
    return null;
  }

  /// The query string for GET /api/v1/logs and /api/v1/logs.csv. Lists
  /// are sorted, so the same filters ask the same way.
  Map<String, String> toQuery({String? beforeId, int? limit}) {
    String list(Iterable<String> v) => (v.toList()..sort()).join(',');
    return {
      if (types.isNotEmpty) 'types': list(types),
      if (severities.isNotEmpty)
        'severities': list(severities.map((s) => s.code)),
      if (sources.isNotEmpty) 'sources': list(sources.map((s) => s.param)),
      if (text.trim().isNotEmpty) 'q': text.trim(),
      if (from != null) 'from': from!.toUtc().toIso8601String(),
      if (to != null) 'to': to!.toUtc().toIso8601String(),
      if (beforeId != null && beforeId.isNotEmpty) 'before_id': beforeId,
      if (limit != null) 'limit': '${limit.clamp(1, 1000)}',
    };
  }

  @override
  bool operator ==(Object other) =>
      other is LogQuery &&
      _sameSet(other.types, types) &&
      _sameSet(other.severities, severities) &&
      _sameSet(other.sources, sources) &&
      other.text == text &&
      other.from == from &&
      other.to == to;

  @override
  int get hashCode => Object.hash(
    Object.hashAllUnordered(types),
    Object.hashAllUnordered(severities),
    Object.hashAllUnordered(sources),
    text,
    from,
    to,
  );
}

bool _sameSet<T>(Set<T> a, Set<T> b) =>
    a.length == b.length && a.containsAll(b);

/// One entry of the site logs.
class LogEntry {
  const LogEntry({
    required this.id,
    required this.at,
    this.type = '',
    this.severity = LogSeverity.info,
    this.sourceKind = '',
    this.sourceId = 0,
    this.sourceName = '',
    this.code = '',
    this.message = '',
    this.data = const {},
  });

  /// "s" and a number for the server's own entries, "a" and the audit
  /// entry's number for a user's.
  final String id;
  final DateTime at;

  /// server, device, user or access.
  final String type;
  final LogSeverity severity;

  /// server, disk, integration, camera, access_system or user; [sourceId]
  /// is 0 for the server and for users, who go by [sourceName].
  final String sourceKind;
  final int sourceId;
  final String sourceName;

  /// The event (camera.offline) or, for a user, the action (camera.update).
  final String code;
  final String message;

  /// More about it, such as the error, or the address a user signed in
  /// from.
  final Map<String, dynamic> data;

  /// The camera the entry is about, or null.
  int? get cameraId => sourceKind == 'camera' && sourceId > 0 ? sourceId : null;

  factory LogEntry.fromJson(Map<String, dynamic> j) {
    String text(String key) => j[key] is String ? j[key] as String : '';
    final data = j['data'];
    return LogEntry(
      id: text('id'),
      at:
          (DateTime.tryParse(text('at')) ??
                  DateTime.fromMillisecondsSinceEpoch(0))
              .toLocal(),
      type: text('type'),
      severity: LogSeverity.of(text('severity')),
      sourceKind: text('source_kind'),
      sourceId: j['source_id'] is num ? (j['source_id'] as num).toInt() : 0,
      sourceName: text('source_name'),
      code: text('code'),
      message: text('message'),
      data: data is Map ? data.cast<String, dynamic>() : const {},
    );
  }
}

/// One page of the site logs, newest first.
class LogPage {
  const LogPage({this.entries = const [], this.nextBeforeId});

  final List<LogEntry> entries;

  /// Where the next, older page starts; null at the end.
  final String? nextBeforeId;

  factory LogPage.fromJson(Map<String, dynamic> j) {
    final next = j['next_before_id'];
    return LogPage(
      entries: [
        if (j['entries'] is List)
          for (final e in j['entries'] as List)
            if (e is Map) LogEntry.fromJson(e.cast<String, dynamic>()),
      ],
      nextBeforeId: next is String && next.isNotEmpty ? next : null,
    );
  }
}

/// The site logs, searched and paged. Admins see everything; operators
/// only device events of their cameras. Servers before 0.22 answer 404.
abstract interface class SiteLogSource {
  /// Entries matching [query], newest first: [limit] of them (1 to 1000),
  /// older than [beforeId] (a page's next_before_id) when given.
  Future<LogPage> logsPage(LogQuery query, {String? beforeId, int limit});

  /// Every entry matching [query] (up to 100,000), newest first. The
  /// server writes each download to the audit log.
  Future<CsvFile> logsCsv(LogQuery query);
}
