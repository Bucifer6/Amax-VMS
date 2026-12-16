/// How each server of a site is doing, for the Site servers list, and all
/// of them added up, for the top bar's health pill. Each server's state
/// comes from its own GET /api/v1/health/overview (see [HealthWatch]).
library;

import '../api/health.dart';
import 'health.dart';

/// What the Site servers list says about one server.
enum SiteState {
  /// Signed in, and the server says everything is working.
  working,

  /// Only warnings.
  warnings,

  /// Something has stopped: video or evidence is being lost now.
  critical,

  /// The last check got no answer at all.
  notAnswering,

  /// The server answered the check with an error.
  unknown,

  /// The server is older than 0.19 and can't report its health.
  older,

  /// The first check is still running.
  checking,

  /// Signed in as a viewer: system health is for operators and admins.
  viewer,

  /// Not signed in to it.
  signedOut,
}

/// One server's state, with its word and, when there is more to say, a
/// sentence about it.
class SiteStatus {
  const SiteStatus(this.state, this.word, {this.detail = ''});

  final SiteState state;

  /// "Working", "2 warnings", "1 critical", "Not answering", "Signed out".
  final String word;
  final String detail;

  /// The health level it is shown in; null for states that say nothing
  /// about the server's health (shown in the offline grey).
  HealthLevel? get level => switch (state) {
    SiteState.working => HealthLevel.ok,
    SiteState.warnings => HealthLevel.warning,
    SiteState.critical || SiteState.notAnswering => HealthLevel.critical,
    _ => null,
  };
}

/// What to say about a server: not [signedIn], or what its [watch] last
/// found. A signed-in server with no watch is one this user can't check.
SiteStatus siteStatus({required bool signedIn, HealthWatch? watch}) {
  if (!signedIn) {
    return const SiteStatus(
      SiteState.signedOut,
      'Signed out',
      detail: 'Sign in to see its health.',
    );
  }
  if (watch == null) {
    return const SiteStatus(
      SiteState.viewer,
      'Signed in',
      detail: 'System health is for operators and admins.',
    );
  }
  if (watch.missing) {
    return const SiteStatus(
      SiteState.older,
      'Update needed',
      detail:
          'This server is older than version 0.19, so it can’t report its '
          'health.',
    );
  }
  final error = watch.error;
  final o = watch.overview;
  if (error != null) {
    if (!watch.unreachable) {
      return SiteStatus(SiteState.unknown, 'Health unknown', detail: error);
    }
    final last = o == null ? '' : ' Last known: ${healthSentence(o)}';
    return SiteStatus(
      SiteState.notAnswering,
      'Not answering',
      detail: '$error$last',
    );
  }
  if (o == null) return const SiteStatus(SiteState.checking, 'Checking');
  return switch (o.level) {
    HealthLevel.ok => const SiteStatus(SiteState.working, 'Working'),
    HealthLevel.warning => SiteStatus(
      SiteState.warnings,
      healthBadgeText(o),
      detail: healthSentence(o),
    ),
    HealthLevel.critical => SiteStatus(
      SiteState.critical,
      healthBadgeText(o),
      detail: healthSentence(o),
    ),
  };
}

/// "Version 0.22.0 · 12 of 14 cameras online", from what [watch] knows:
/// the version from the last answer, and the cameras only while the last
/// check worked. Empty when it knows neither.
String siteFacts(HealthWatch? watch) {
  final o = watch?.overview;
  if (watch == null || o == null) return '';
  final cameras = o.cameras;
  return [
    if (o.version.isNotEmpty) 'Version ${o.version}',
    if (cameras != null && watch.error == null)
      cameras.total == 1
          ? '${cameras.online} of 1 camera online'
          : '${cameras.online} of ${cameras.total} cameras online',
  ].join(' · ');
}

/// Every server the user can check, added up for the top bar.
class SiteTotal {
  const SiteTotal({
    required this.servers,
    this.critical = 0,
    this.warnings = 0,
    this.notAnswering = 0,
    this.notChecked = 0,
    this.checking = 0,
    this.signedOut = 0,
  });

  final int servers;

  /// Critical problems and warnings, over every server that answered.
  final int critical, warnings;

  /// Servers that did not answer their last check.
  final int notAnswering;

  /// Servers that can't say: older than 0.19, or answered with an error.
  final int notChecked;

  /// Servers whose first check is still running.
  final int checking;

  /// Servers of the site the app knows but is not signed in to, so it
  /// can't check them.
  final int signedOut;

  /// What needs someone, for the pill's count on narrow top bars.
  int get count => critical + warnings + notAnswering + signedOut;

  /// Critical when any server has a critical problem or does not answer;
  /// null when nothing is known yet, or only that some can't say.
  HealthLevel? get level {
    if (critical > 0 || notAnswering > 0) return HealthLevel.critical;
    if (warnings > 0) return HealthLevel.warning;
    if (checking > 0 || notChecked > 0 || signedOut > 0) return null;
    return HealthLevel.ok;
  }

  /// Each part of [word], the most serious first.
  List<String> get _parts => [
    if (critical > 0) '$critical critical',
    if (notAnswering > 0) '$notAnswering not answering',
    if (warnings > 0) warnings == 1 ? '1 warning' : '$warnings warnings',
    if (notChecked > 0) '$notChecked not checked',
    if (signedOut > 0) '$signedOut signed out',
  ];

  /// "All working", "1 critical · 2 warnings", "1 not answering",
  /// "1 signed out", "Checking".
  String get word {
    final parts = _parts;
    if (parts.isNotEmpty) return parts.join(' · ');
    return checking > 0 ? 'Checking' : 'All working';
  }

  /// Only the most serious part of [word]: "1 critical", "All working".
  String get worst =>
      _parts.firstOrNull ?? (checking > 0 ? 'Checking' : 'All working');

  String get _servers => servers == 1 ? '1 server' : '$servers servers';

  /// Everything: "2 servers · 1 critical · 3 warnings".
  String get text => '$_servers · $word';

  /// What the pill shows, short enough for the top bar: "2 servers · 1
  /// critical". The rest is in [text].
  String get short => '$_servers · $worst';
}

/// Adds up [watches], one for each server the user can check, and
/// [signedOut] servers of the site the app is not signed in to.
SiteTotal siteTotal(Iterable<HealthWatch> watches, {int signedOut = 0}) {
  var servers = signedOut, critical = 0, warnings = 0;
  var notAnswering = 0, notChecked = 0, checking = 0;
  for (final w in watches) {
    servers++;
    final status = siteStatus(signedIn: true, watch: w);
    final o = w.overview;
    switch (status.state) {
      case SiteState.notAnswering:
        notAnswering++;
      case SiteState.unknown || SiteState.older || SiteState.viewer:
        notChecked++;
      case SiteState.checking || SiteState.signedOut:
        checking++;
      case SiteState.working:
        break;
      case SiteState.warnings:
        // A server that says warning but lists none still counts once.
        warnings += o!.warningCount == 0 ? 1 : o.warningCount;
      case SiteState.critical:
        critical += o!.criticalCount == 0 ? 1 : o.criticalCount;
        warnings += o.warningCount;
    }
  }
  return SiteTotal(
    servers: servers,
    critical: critical,
    warnings: warnings,
    notAnswering: notAnswering,
    notChecked: notChecked,
    checking: checking,
    signedOut: signedOut,
  );
}
