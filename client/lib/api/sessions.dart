/// Who is signed in now, for Settings > Users > Signed in now (servers
/// from 0.22).
library;

/// One session: a user signed in on one app or script.
class SignedInSession {
  const SignedInSession({
    required this.id,
    required this.username,
    required this.signedInAt,
    required this.lastUsedAt,
    this.userId = 0,
    this.role = '',
    this.client = '',
    this.device = '',
    this.ip = '',
    this.liveStreams = 0,
    this.cameras = const [],
    this.isThis = false,
  });

  /// The session's id; not its token.
  final String id;
  final int userId;
  final String username;
  final String role;

  /// What signed in, as it named itself ("Amax app 0.22; Windows"),
  /// "Amax app (older)" for an app before 0.22, "API" for a script, or
  /// empty for a session from before servers named it.
  final String client;

  /// The computer's name, or empty.
  final String device;

  /// The address it signed in from.
  final String ip;
  final DateTime signedInAt;

  /// When it was last used; the server moves it on at most once a minute.
  final DateTime lastUsedAt;

  /// Live video streams it has open, and the cameras they show.
  final int liveStreams;
  final List<int> cameras;

  /// Whether it is the session this app is signed in with.
  final bool isThis;

  factory SignedInSession.fromJson(Map<String, dynamic> j) {
    DateTime at(String k) =>
        DateTime.tryParse(j[k] as String? ?? '')?.toLocal() ??
        DateTime.fromMillisecondsSinceEpoch(0);
    return SignedInSession(
      id: j['id'] as String? ?? '',
      userId: (j['user_id'] as num?)?.toInt() ?? 0,
      username: j['username'] as String? ?? '',
      role: j['role'] as String? ?? '',
      client: j['client'] as String? ?? '',
      device: j['device'] as String? ?? '',
      ip: j['ip'] as String? ?? '',
      signedInAt: at('signed_in_at'),
      lastUsedAt: at('last_used_at'),
      liveStreams: (j['live_streams'] as num?)?.toInt() ?? 0,
      cameras: [
        for (final c in (j['cameras'] as List? ?? const []))
          if (c is num) c.toInt(),
      ],
      isThis: j['this'] == true,
    );
  }
}

/// What the app sends as X-Amax-Client: "Amax app 0.22; Windows" for a
/// [version] such as "v0.22.0", or "Amax app; Windows" without one.
String appClientName(String version, String platform) {
  var v = version.trim();
  if (v.startsWith('v')) v = v.substring(1);
  final parts = v.split('.');
  if (parts.length >= 2) v = '${parts[0]}.${parts[1]}';
  return v.isEmpty ? 'Amax app; $platform' : 'Amax app $v; $platform';
}

/// What a session's client is, for its icon and word.
enum ClientKind { app, api, other, unknown }

/// A session's client in plain words, such as "App on Windows", "App
/// (older version)" or "API",
/// with what kind it is and the platform the app named.
({ClientKind kind, String label, String platform}) describeClient(
  String client,
) {
  final c = client.trim();
  if (c.isEmpty) {
    return (kind: ClientKind.unknown, label: 'Not known', platform: '');
  }
  if (c.toUpperCase() == 'API') {
    return (kind: ClientKind.api, label: 'API', platform: '');
  }
  if (c.toLowerCase() == 'amax app (older)') {
    // An app before 0.22, which didn't name itself.
    return (kind: ClientKind.app, label: 'App (older version)', platform: '');
  }
  if (c.toLowerCase().startsWith('amax app')) {
    final semi = c.indexOf(';');
    final platform = semi < 0 ? '' : c.substring(semi + 1).trim();
    return (
      kind: ClientKind.app,
      label: platform.isEmpty ? 'App' : 'App on $platform',
      platform: platform,
    );
  }
  return (kind: ClientKind.other, label: c, platform: '');
}

/// How long ago, or for how long, in short words: "2 days 4 h",
/// "3 h 10 min", "5 min", or "Under a minute".
String spanText(Duration d) {
  if (d.isNegative) d = Duration.zero;
  final days = d.inDays, hours = d.inHours % 24, mins = d.inMinutes % 60;
  if (days > 0) {
    final day = days == 1 ? '1 day' : '$days days';
    return hours > 0 ? '$day $hours h' : day;
  }
  if (d.inHours > 0) return mins > 0 ? '$hours h $mins min' : '$hours h';
  if (d.inMinutes > 0) return '$mins min';
  return 'Under a minute';
}

/// When something was last used: "Just now", "3 min ago", "2 h ago" or
/// "4 days ago".
String agoText(Duration d) {
  if (d.isNegative) d = Duration.zero;
  if (d.inMinutes < 1) return 'Just now';
  if (d.inHours < 1) return '${d.inMinutes} min ago';
  if (d.inDays < 1) return '${d.inHours} h ago';
  return d.inDays == 1 ? '1 day ago' : '${d.inDays} days ago';
}

/// What a session is watching: "2 cameras", "1 camera" or "Nothing".
String watchingText(SignedInSession s) {
  final n = s.cameras.length;
  if (n == 0 && s.liveStreams == 0) return 'Nothing';
  if (n == 0) {
    return s.liveStreams == 1 ? '1 stream' : '${s.liveStreams} streams';
  }
  return n == 1 ? '1 camera' : '$n cameras';
}

/// The Signed in now calls; [ApiClient] in the app.
abstract interface class SessionSource {
  /// Everyone signed in now. Servers up to 0.21 throw [NotOnServer].
  Future<List<SignedInSession>> signedInSessions();

  /// Signs out the sessions [ids], or with [allButMe] everyone but this
  /// app; returns how many ended. The server wants the admin's
  /// [password], and [code] with two-factor sign-in, unless they signed
  /// in moments ago.
  Future<int> endSessions({
    List<String> ids = const [],
    bool allButMe = false,
    String password = '',
    String code = '',
  });
}
