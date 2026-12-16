/// The audit log: who did what, when and from where. Servers from 0.19
/// search it, page through it, save it as CSV and keep it for a set time.
library;

import 'models.dart' show AuditEntry;

/// Which audit entries to show; empty fields don't narrow it.
class AuditQuery {
  const AuditQuery({
    this.actor = '',
    this.action = '',
    this.text = '',
    this.after,
    this.before,
  });

  /// Who did it: their whole user name, any case, or "system" or
  /// "server".
  final String actor;

  /// The start of the action's name, such as "user." or "login".
  final String action;

  /// Text anywhere in the action, the details or the address.
  final String text;

  /// Entries at or after [after] and before [before].
  final DateTime? after, before;

  /// The longest name or text the server takes.
  static const maxText = 200;

  bool get isEmpty =>
      actor.trim().isEmpty &&
      action.trim().isEmpty &&
      text.trim().isEmpty &&
      after == null &&
      before == null;

  /// What is wrong with the filters, in words, or null when the server
  /// will take them.
  String? get problem {
    if (actor.trim().length > maxText) {
      return 'A name is at most $maxText characters.';
    }
    if (text.trim().length > maxText) {
      return 'Search for at most $maxText characters.';
    }
    final a = action.trim().toLowerCase();
    if (a.isNotEmpty && !RegExp(r'^[a-z0-9_.]{1,64}$').hasMatch(a)) {
      return 'An action is the start of its name, such as "user." or '
          '"alarm.".';
    }
    final from = after, to = before;
    if (from != null && to != null && !from.isBefore(to)) {
      return 'The start of the range must be before its end.';
    }
    return null;
  }

  /// The query string for GET /api/v1/audit and /api/v1/audit.csv.
  Map<String, String> toQuery({int? beforeId, int? limit}) => {
    if (actor.trim().isNotEmpty) 'actor': actor.trim(),
    if (action.trim().isNotEmpty) 'action': action.trim().toLowerCase(),
    if (text.trim().isNotEmpty) 'q': text.trim(),
    if (after != null) 'after': after!.toUtc().toIso8601String(),
    if (before != null) 'before': before!.toUtc().toIso8601String(),
    if (beforeId != null && beforeId > 0) 'before_id': '$beforeId',
    if (limit != null) 'limit': '${limit.clamp(1, 1000)}',
  };

  /// Whether [e] matches, as the server would decide it. Servers older
  /// than 0.19 send their newest entries whatever was asked, so the app
  /// picks out the matching ones itself.
  bool matches(AuditEntry e) {
    final who = actor.trim().toLowerCase();
    if (who.isNotEmpty && e.actor.toLowerCase() != who) return false;
    final a = action.trim().toLowerCase();
    if (a.isNotEmpty && !e.action.toLowerCase().startsWith(a)) return false;
    final q = text.trim().toLowerCase();
    if (q.isNotEmpty &&
        ![e.action, e.target, e.ip].any((s) => s.toLowerCase().contains(q))) {
      return false;
    }
    if (after != null && e.at.isBefore(after!)) return false;
    if (before != null && !e.at.isBefore(before!)) return false;
    return true;
  }

  @override
  bool operator ==(Object other) =>
      other is AuditQuery &&
      other.actor == actor &&
      other.action == action &&
      other.text == text &&
      other.after == after &&
      other.before == before;

  @override
  int get hashCode => Object.hash(actor, action, text, after, before);
}

/// One page of the audit log, newest first.
class AuditPage {
  const AuditPage({this.entries = const [], this.nextBeforeId});

  final List<AuditEntry> entries;

  /// Where the next, older page starts; null at the end of the log.
  final int? nextBeforeId;

  factory AuditPage.fromJson(Map<String, dynamic> j) {
    final next = j['next_before_id'];
    return AuditPage(
      entries: [
        if (j['entries'] is List)
          for (final e in j['entries'] as List)
            if (e is Map) AuditEntry.fromJson(e.cast<String, dynamic>()),
      ],
      nextBeforeId: next is num && next > 0 ? next.toInt() : null,
    );
  }
}

/// How long the server keeps audit entries.
class AuditSettings {
  const AuditSettings({
    this.retentionDays = 365,
    this.defaultRetentionDays = 365,
    this.minRetentionDays = 30,
    this.maxRetentionDays = 3660,
  });

  /// Days entries are kept; 0 keeps them forever.
  final int retentionDays;
  final int defaultRetentionDays, minRetentionDays, maxRetentionDays;

  bool get forever => retentionDays == 0;

  /// What is wrong with keeping entries [days] days, in words, or null.
  String? problem(int days) =>
      days == 0 || (days >= minRetentionDays && days <= maxRetentionDays)
      ? null
      : 'Keep them for $minRetentionDays to $maxRetentionDays days.';

  factory AuditSettings.fromJson(Map<String, dynamic> j) {
    int read(String key, int fallback) =>
        j[key] is num ? (j[key] as num).toInt() : fallback;
    return AuditSettings(
      retentionDays: read('retention_days', 365),
      defaultRetentionDays: read('default_retention_days', 365),
      minRetentionDays: read('min_retention_days', 30),
      maxRetentionDays: read('max_retention_days', 3660),
    );
  }
}

/// The kinds of action people filter the audit log by: the start of the
/// action's name, and what it is in words.
const auditActionKinds = <(String, String)>[
  ('login', 'Sign-ins'),
  ('logout', 'Sign-outs'),
  ('password.', 'Passwords'),
  ('user.', 'Users'),
  ('camera.', 'Cameras'),
  ('video.', 'Video watched or saved'),
  ('video.live', 'Live video watched'),
  ('video.playback', 'Recordings watched'),
  ('video.picture', 'Pictures saved'),
  ('export', 'Clips exported'),
  ('alarm.', 'Alarms'),
  ('incident.', 'Incidents'),
  ('report.', 'Reports'),
  ('ptz.', 'Camera moves'),
  ('bookmark.', 'Bookmarks'),
  ('door.', 'Doors'),
  ('access.', 'Access control'),
  ('integration.', 'Integrations'),
  ('map.', 'Maps'),
  ('rule.', 'Rules'),
  ('webhook.', 'Webhooks'),
  ('settings.', 'Settings'),
  ('audit.', 'Audit log'),
];

/// The family an action belongs to: the part of its name before the
/// first dot ("user" for "user.add").
String auditFamily(String action) {
  final dot = action.indexOf('.');
  return (dot < 0 ? action : action.substring(0, dot)).toLowerCase();
}

/// Whether an action records something that failed or was cut short.
bool auditFailed(String action) =>
    action.endsWith('failed') || action.endsWith('.incomplete');
