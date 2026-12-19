import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math' show min;
import 'dart:typed_data';

import 'package:crypto/crypto.dart';

import 'activity.dart';
import 'alarm_pictures.dart';
import 'audit.dart';
import 'clocks.dart';
import 'devices.dart';
import 'disks.dart';
import 'event_prefs.dart';
import 'health.dart';
import 'http_reader.dart';
import 'logs.dart';
import 'models.dart';
import 'mp4_clock.dart';
import 'reports.dart';
import 'relay.dart';
import 'sessions.dart';

export 'relay.dart' show PairLink, RelayAddress, RelayTunnel;
import 'sse.dart';

/// The server answered with an error.
class ApiException implements Exception {
  const ApiException(this.statusCode, this.message);

  final int statusCode;
  final String message;

  @override
  String toString() => message;
}

/// An export stopped because the user cancelled it.
class ExportCancelled implements Exception {
  const ExportCancelled();

  @override
  String toString() => 'The export was cancelled.';
}

/// An exported clip did not arrive whole: the connection broke part way,
/// or what arrived does not match the SHA-256 and length the server sent
/// after it.
class ExportIncomplete implements Exception {
  const ExportIncomplete(this.message);

  final String message;

  @override
  String toString() => message;
}

/// The trailers that follow an exported clip from server 0.19: its SHA-256
/// in hex, and its length in bytes.
const exportSha256Trailer = 'Amax-Sha256';
const exportBytesTrailer = 'Amax-Bytes';

/// Words for an error, for people: the server's own message, or a plain
/// explanation of a network failure instead of Dart's exception text.
String errorText(Object e) {
  if (e is ApiException) return e.message;
  if (e is TimeoutException) {
    return 'The server did not answer in time. Check the connection and try again.';
  }
  if (e is HandshakeException || e is TlsException) {
    return 'The secure connection to the server failed.';
  }
  if (e is SocketException) {
    return 'Cannot reach the server. Check the address and the network.';
  }
  if (e is HttpException) return 'The connection to the server was cut off.';
  if (e is FormatException) {
    return 'The server sent an answer this app cannot read.';
  }
  return e.toString();
}

/// The password was right, and the user signs in with a code from an
/// authenticator app too. Also thrown when that code was wrong.
class TwoFactorRequired extends ApiException {
  const TwoFactorRequired(super.statusCode, super.message);
}

/// The server wants the user's password again (and, with [twoFactor],
/// the code from their authenticator app) before a change that weakens
/// what it keeps. Also thrown when they were wrong.
class PasswordRequired extends ApiException {
  const PasswordRequired(
    super.statusCode,
    super.message, {
    this.twoFactor = false,
  });

  final bool twoFactor;
}

/// The server has no such endpoint: it is older than this app.
class NotOnServer extends ApiException {
  const NotOnServer(super.statusCode, super.message);
}

/// The error for a failed answer with [status] and decoded body [json]:
/// the server's own message, and what it asks for when that is the
/// user's password or code.
ApiException apiError(int status, Object? json) {
  final msg = json is Map && json['error'] is String
      ? json['error'] as String
      : 'The server answered $status.';
  if (json is Map && json['password_required'] == true) {
    return PasswordRequired(
      status,
      msg,
      twoFactor: json['two_factor_required'] == true,
    );
  }
  if (json is Map && json['two_factor_required'] == true) {
    return TwoFactorRequired(status, msg);
  }
  // An older server's "404 page not found" isn't JSON.
  if (status == 404 && json is! Map) return NotOnServer(status, msg);
  return ApiException(status, msg);
}

/// Whether [e] says the server is too old for what was asked: it has no
/// such endpoint, or none for that method.
bool olderServer(Object e) =>
    e is NotOnServer || (e is ApiException && e.statusCode == 405);

/// A new authenticator secret, from [TwoFactorSource.setupTwoFactor].
typedef TwoFactorSetup = ({String secret, String uri});

/// The signed-in user's own two-factor sign-in.
abstract interface class TwoFactorSource {
  /// Starts setting up, after checking the password. Nothing changes
  /// until [enableTwoFactor] confirms a code. When two-factor sign-in is
  /// already on, servers after 0.19.0 also want a [code] from the app in
  /// use, and throw [TwoFactorRequired] without it; older ones ignore it.
  Future<TwoFactorSetup> setupTwoFactor(String password, {String code = ''});
  Future<void> enableTwoFactor(String code);
  Future<void> disableTwoFactor(String code);
}

/// The server's certificate isn't the one the user trusted. The server makes
/// its own certificate, so on first connection the user compares
/// [fingerprint] with the "TLS certificate" line the server logs at start.
class UntrustedCertificate implements Exception {
  const UntrustedCertificate(this.fingerprint, {required this.changed});

  /// SHA-256 of the certificate, as 64 hex digits.
  final String fingerprint;

  /// True when a different certificate was trusted before, which can mean
  /// someone is intercepting the connection.
  final bool changed;

  @override
  String toString() => changed
      ? 'The server certificate has changed.'
      : 'The server certificate is not trusted yet.';
}

/// SHA-256 fingerprint of a certificate, in the same form the server logs.
String certificateFingerprint(X509Certificate cert) =>
    sha256.convert(cert.der).toString();

/// Normalises what a user typed ("192.168.1.10", "vms.local:7443",
/// "https://vms") to the server's base URL. The API port defaults to 7443.
Uri serverUri(String input) {
  var text = input.trim();
  if (text.isEmpty) throw const FormatException('Enter the server address.');
  if (!text.contains('://')) text = 'https://$text';
  final u = Uri.parse(text);
  if (u.scheme != 'https') {
    throw const FormatException('The server only accepts https.');
  }
  if (u.host.isEmpty) throw const FormatException('Enter the server address.');
  return Uri(scheme: 'https', host: u.host, port: u.hasPort ? u.port : 7443);
}

/// The media server's answer to a WebRTC offer.
class WhepAnswer {
  const WhepAnswer(this.sdp, this.session);

  final String sdp;

  /// Where to send DELETE to end the session, when the server gave one.
  final Uri? session;
}

/// What the camera board reads from a server; [ApiClient] in the app.
abstract interface class VmsSource {
  Future<List<Camera>> cameras();
  Future<ServerStatus> status();
  Future<MediaInfo> mediaInfo();

  /// Live events until the stream ends or fails; the caller reconnects.
  /// [onOpen] runs once, when the server has answered and the stream is
  /// open, before any event: a quiet server may send none for a long
  /// time, but signs of life every 25 seconds.
  Stream<VmsEvent> events({void Function()? onOpen});

  /// Alarms that started between [after] and [before], newest first, or
  /// with [byPriority] the most urgent first. [minPriority] (1 to 4) and
  /// [state] (an [AlarmState]'s wire name) narrow them down on servers
  /// from 0.19; older servers ignore them. [olderThan], in place of
  /// [before], asks for the page after an alarm already listed: servers
  /// with before_id also list the alarms that started at the same moment
  /// with a lower id, older ones only those that started earlier.
  /// [claimed] ([AlarmClaim]'s wire name) keeps the alarms the user has,
  /// someone else has or nobody has, on servers that filter by it; older
  /// servers ignore it, so callers filter what comes back too.
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  });

  /// Records that the user has seen an alarm (operators and admins).
  Future<Alarm> acknowledge(int alarmId);
}

/// The kinds and sources of alarm seen, such as a camera's own "Day
/// activity" rule. Servers up to 0.20 have none and throw [NotOnServer]
/// (see [olderServer]).
abstract interface class AlarmNameSource {
  /// Each kind and source of alarm that started between [after] and
  /// [before] (the server's last 30 days when [after] is null), on
  /// [cameraId] or on every camera the user may see, most alarms first.
  Future<List<AlarmName>> alarmNames({
    int? cameraId,
    DateTime? after,
    DateTime? before,
  });
}

/// A camera's pixel motion tried with draft settings on its own
/// pictures, before they are saved (admins). Servers up to 0.20 have none
/// and throw [NotOnServer] (see [olderServer]).
abstract interface class MotionPreviewSource {
  /// Starts a preview on [cameraId] with [draft], in place of any running
  /// there. It stops by itself after 2 minutes.
  Future<MotionLevel> startMotionPreview(int cameraId, Analytics draft);

  /// What the camera's preview saw in its latest picture. An
  /// [ApiException] with status 404 when it has none.
  Future<MotionLevel> motionPreview(int cameraId);

  /// Stops the camera's preview.
  Future<void> stopMotionPreview(int cameraId);
}

/// The analytics' outlines over live video. Servers before 0.19 have none.
abstract interface class LiveBoxSource {
  /// The latest outlines of each camera the user may see, by camera.
  Future<Map<int, List<LiveBox>>> liveBoxes();
}

/// Talking through a camera's speaker (the ONVIF audio backchannel).
/// Servers before 0.26 can't.
abstract interface class TalkSource {
  /// Whether operators can talk through the camera, and who is talking.
  Future<TalkInfo> talkInfo(int cameraId);

  /// Opens the camera's speaker for sound recorded at [rate] Hz (16-bit
  /// mono PCM). Throws [ApiException] with the reason when it can't.
  Future<TalkLink> openTalk(int cameraId, {int rate = talkSampleRate});
}

/// The rate the app records the microphone at for a camera's speaker.
/// The server takes it down to the 8 kHz cameras play.
const talkSampleRate = 16000;

/// An open way to a camera's speaker.
abstract class TalkLink {
  /// Sends 16-bit little-endian mono PCM.
  void send(Uint8List pcm);

  /// Completes when the speaker closes, with the reason, or null when the
  /// app closed it.
  Future<String?> get ended;

  /// Closes the speaker.
  Future<void> close();
}

/// [TalkLink] over the server's WebSocket.
class WebSocketTalkLink implements TalkLink {
  WebSocketTalkLink._(this._ws);

  final WebSocket _ws;
  final _ended = Completer<String?>();
  bool _closing = false;

  /// Waits for the server to say the speaker is open.
  static Future<WebSocketTalkLink> start(WebSocket ws) async {
    final link = WebSocketTalkLink._(ws);
    final opened = Completer<void>();
    ws.listen(
      (m) {
        if (m is! String) return;
        final j = jsonDecode(m);
        if (j is! Map) return;
        switch (j['state']) {
          case 'open':
            if (!opened.isCompleted) opened.complete();
          case 'ended':
            final why = j['error'] as String?;
            if (!opened.isCompleted) {
              opened.completeError(
                ApiException(502, why ?? 'The camera\'s speaker did not open'),
              );
            }
            link._end(why);
        }
      },
      onDone: () {
        if (!opened.isCompleted) {
          opened.completeError(
            const ApiException(502, 'The server closed the connection'),
          );
        }
        link._end(link._closing ? null : 'The connection to the server closed');
      },
      onError: (Object _) {},
      cancelOnError: false,
    );
    try {
      await opened.future.timeout(const Duration(seconds: 20));
    } on TimeoutException {
      await ws.close();
      throw const ApiException(504, 'The camera\'s speaker did not answer');
    } catch (_) {
      await ws.close();
      rethrow;
    }
    return link;
  }

  void _end(String? why) {
    if (!_ended.isCompleted) _ended.complete(why);
  }

  @override
  void send(Uint8List pcm) {
    if (_ended.isCompleted) return;
    _ws.add(pcm);
  }

  @override
  Future<String?> get ended => _ended.future;

  @override
  Future<void> close() async {
    if (_ended.isCompleted) return;
    _closing = true;
    _ws.add('stop');
    // The server answers and closes; don't wait long for it.
    await _ended.future.timeout(
      const Duration(seconds: 2),
      onTimeout: () => null,
    );
    await _ws.close();
    _end(null);
  }
}

/// Quick actions on a live tile: recording on demand and raising an
/// alarm by hand. Servers before 0.16 have neither.
abstract interface class TileActionSource {
  /// Records a camera for [minutes] from now, whatever its schedule says;
  /// returns when it stops.
  Future<DateTime?> recordNow(int cameraId, int minutes);

  /// Stops recording started by [recordNow].
  Future<void> stopRecordNow(int cameraId);

  /// Cameras recording on demand, with when each stops.
  Future<Map<int, DateTime>> manualRecordings();

  /// Raises an alarm on a camera for operators to deal with.
  Future<Alarm> raiseAlarm(int cameraId, {String note = ''});
}

/// Working an alarm through: who has it, notes, and the rule's response
/// plan. Servers before 0.11 have none of it.
abstract interface class AlarmResponseSource {
  /// One alarm with its notes and response plan.
  Future<Alarm> alarm(int id);

  /// Says the user is dealing with the alarm, or with [release] no longer.
  Future<Alarm> claimAlarm(int id, {bool release = false});

  Future<AlarmNote> addAlarmNote(int id, String text);

  /// Acknowledges the alarm, keeping [note] with it when not empty.
  Future<Alarm> acknowledgeWithNote(int id, String note);
}

/// Handling alarms through to the end: resolving them with an outcome,
/// snoozing them, forwarding them to someone else and acknowledging many
/// at once, by the server's alarm settings. Servers before 0.19 have none
/// of it.
abstract interface class AlarmLifecycleSource {
  /// Closes the alarm with an outcome code from the alarm settings (empty
  /// for none) and a note, acknowledging it first if nobody has.
  Future<Alarm> resolveAlarm(
    int id, {
    String disposition = '',
    String note = '',
  });

  /// Sets the alarm aside for 1 to 480 minutes; 0 brings it back now.
  Future<Alarm> snoozeAlarm(int id, int minutes, {String note = ''});

  /// Hands the alarm to another operator or admin, who then has it.
  Future<Alarm> forwardAlarm(int id, String to, {String note = ''});

  /// Who the alarm can be forwarded to: enabled operators and admins,
  /// other than the user, who can see its camera.
  Future<List<ForwardTarget>> forwardTargets(int id);

  /// Acknowledges many alarms at once, keeping [note] with each.
  Future<AckResult> acknowledgeAlarms(List<int> ids, {String note = ''});

  /// The alarm settings of the server that [alarmId] is on, or of the
  /// home server for 0.
  Future<AlarmSettings> alarmSettings({int alarmId = 0});

  /// Saves the alarm settings (admins); returns them as saved.
  Future<AlarmSettings> saveAlarmSettings(AlarmSettings settings);
}

/// The footage search over people and vehicles the server has seen.
abstract interface class ObjectSource {
  /// Searches in plain words, such as "red car" or "person with a
  /// backpack"; an empty query lists everything.
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  });

  /// A small JPEG of the object at its clearest.
  Future<Uint8List> objectPicture(int id);

  /// The classes users taught, by name.
  Future<List<TaughtClass>> classes();

  /// Teaches a class from example pictures (admins): at least three of
  /// it, and optionally some of what it isn't.
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  });

  /// Forgets a class (admins).
  Future<void> deleteClass(int id);
}

/// Live video limits and load (admins).
abstract interface class StreamingSource {
  Future<StreamingInfo> streaming();
  Future<StreamLimits> setStreamLimits(StreamLimits limits);
}

/// Encrypted links to cameras (admins).
abstract interface class CameraEncryptionSource {
  /// With [video] true, checks the camera again and uses HTTPS and RTSPS
  /// where it can; false moves its video back to plain RTSP.
  Future<Camera> setCameraEncryption(int cameraId, {required bool video});
}

/// Training the detector on the site's own pictures (admins).
abstract interface class TrainingSource {
  Future<TrainingSet> trainingPictures();

  /// Takes a picture from the camera now and keeps it for labelling.
  Future<TrainingPicture> takeTrainingPicture(int cameraId);
  Future<Uint8List> trainingPicture(int id);
  Future<TrainingPicture> setTrainingBoxes(int id, List<TrainingBox> boxes);
  Future<void> deleteTrainingPicture(int id);

  /// The labelled pictures as a zip for train_detector.py.
  Future<Uint8List> trainingKit();
  Future<SiteDetector> siteDetector();

  /// Installs the training script's amaxvms-detector.zip.
  Future<SiteDetector> installSiteDetector(List<int> zipped);
  Future<void> removeSiteDetector();
}

/// Bookmarks on recordings: anyone can read them, operators add them.
abstract interface class BookmarkSource {
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  });

  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  });

  /// Operators can remove their own bookmarks, admins anyone's. Servers
  /// after 0.19.0 ask for the password again for someone else's, as a
  /// bookmark keeps the video it marks.
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  });
}

/// Site maps: what the Maps page reads and, for admins, changes.
abstract interface class MapSource {
  Future<List<SiteMap>> maps();
  Future<SiteMap> map(int id);
  Future<SiteMap> createMap(String name);
  Future<SiteMap> saveMap(SiteMap m);
  Future<void> deleteMap(int id);
  Future<Uint8List> mapImage(int id);
  Future<SiteMap> uploadMapImage(int id, List<int> image);

  /// Points and doors that map icons can show.
  Future<List<Point>> points();
  Future<List<Door>> doors();
}

/// A camera's own picture and stream settings (admins).
abstract interface class CameraDeviceSource {
  Future<CameraDeviceSettings> cameraSettings(int cameraId);
  Future<void> setPicture(int cameraId, PictureSettings change);

  /// Changes a stream; zero (or null) values are left as they are.
  Future<void> setStream(
    int cameraId,
    String token, {
    int width = 0,
    int height = 0,
    int frameRate = 0,
    int bitrate = 0,
    int gop = 0,
    double? quality,
  });
}

/// A camera's motorised lens focus, picture rotation and IR lamp
/// (admins).
abstract interface class CameraLensSource {
  /// "near" or "far" moves the focus until "stop"; "auto" focuses once.
  Future<void> cameraFocus(int cameraId, String action);

  /// Turns the picture: [rotate] OFF, ON (by [degree]) or AUTO.
  Future<void> setCameraRotation(int cameraId, String rotate, int degree);

  /// Sets the IR lamp On, Off or Auto.
  Future<void> setCameraIrLamp(int cameraId, String state);
}

/// How far the apps turn a camera's picture, for a camera that can't turn
/// it itself (admins). Recording and streams carry on untouched.
abstract interface class CameraTurnSource {
  /// Turns the picture [turn] degrees clockwise (0, 90, 180 or 270)
  /// wherever the apps show it. Answers with the camera as it is now.
  Future<Camera> setCameraTurn(int cameraId, int turn);
}

/// A camera's own IP settings (admins).
abstract interface class CameraNetworkSource {
  Future<CameraNetworkReply> cameraNetwork(int cameraId);

  /// Sends new settings to the camera. The reply says whether the server
  /// is now looking for the camera at its new address.
  Future<NetworkChange> setCameraNetwork(
    int cameraId,
    CameraNetworkSettings settings,
  );
}

/// Pan, tilt and zoom (operators and admins).
abstract interface class PtzSource {
  Future<PtzInfo> ptzInfo(int cameraId);

  /// Starts moving at speeds from -1 to 1. The camera stops by itself
  /// about a second after the last call, so repeat it while moving.
  Future<void> ptzMove(
    int cameraId, {
    double pan = 0,
    double tilt = 0,
    double zoom = 0,
  });
  Future<void> ptzStop(int cameraId);
  Future<void> ptzPreset(int cameraId, String token);

  /// Turns the camera to a click ([w] and [h] 0) or to a box on its
  /// picture, zooming so the box fills the view ([out]: the view shrinks
  /// into the box instead). [x] and [y] are the click or the box's middle;
  /// all are fractions of the picture from its top-left corner. [aspect] is
  /// the picture's width over its height. Says whether the camera could
  /// aim exactly or the server had to estimate.
  Future<PtzPointResult> ptzPoint(
    int cameraId, {
    required double x,
    required double y,
    double w = 0,
    double h = 0,
    bool out = false,
    double aspect = 0,
  });

  /// The camera's digital outputs; empty when it has none or did not say.
  Future<List<Relay>> relays(int cameraId);

  /// Switches an output on or off, or on for [seconds] and then off.
  Future<void> setRelay(
    int cameraId,
    String token, {
    required bool active,
    int seconds = 0,
  });
}

/// Checks exported clips against the server's record of exports.
abstract interface class ExportSource {
  /// The exports whose file had this SHA-256; empty means the file was
  /// changed, or not exported by this server.
  Future<List<ExportRecord>> verifyExport(String sha256);
}

/// An incident's printable report: the file name the server gave it and
/// the HTML page.
typedef IncidentReport = ({String fileName, Uint8List html});

/// A CSV file from the server: the name it gave it, what it holds, and
/// whether it was cut short because too much matched.
typedef CsvFile = ({String fileName, Uint8List bytes, bool truncated});

/// Alarm reports for supervisors: operators and admins, over the cameras
/// they see. Servers before 0.19 have none (see [olderServer]).
abstract interface class ReportSource {
  Future<AlarmReport> alarmReport(ReportQuery query);

  /// Every alarm of the report, one row each, newest first. The server
  /// writes each download to its audit log.
  Future<CsvFile> alarmReportCsv(ReportQuery query);
}

/// A server's health overview, for operators and admins: its problems
/// and parts, over the cameras the user sees. Servers before 0.19 have
/// none (see [olderServer]).
abstract interface class HealthSource {
  Future<HealthOverview> healthOverview();

  /// Tells the server its clock is right after it jumped ahead, so it
  /// deletes old recordings again (admins, on problems with
  /// [acceptClockAction]). It can need the user's [password], and [code]
  /// with two-factor sign-in: [PasswordRequired] says so. A 409 says
  /// deleting is not paused for the clock.
  Future<void> acceptClock({String password = '', String code = ''});
}

/// The audit log, searched and paged, for admins. Servers before 0.19
/// send only their newest entries and ignore the filters; they have no
/// audit settings (see [olderServer]).
abstract interface class AuditSource {
  /// Entries matching [query], newest first: [limit] of them (1 to 1000),
  /// older than [beforeId] when given.
  Future<AuditPage> auditPage(AuditQuery query, {int? beforeId, int limit});

  /// Every entry matching [query] (up to 100,000), newest first. The
  /// server writes each download to the audit log too.
  Future<CsvFile> auditCsv(AuditQuery query);

  Future<AuditSettings> auditSettings();

  /// Keeps entries [retentionDays] days (0: forever). Keeping them for
  /// less time can need the user's [password], and [code] with two-factor
  /// sign-in: [PasswordRequired] says so.
  Future<AuditSettings> setAuditSettings(
    int retentionDays, {
    String password,
    String code,
  });

  /// Everyone who can sign in, to pick whose actions to see.
  Future<List<UserAccount>> users();
}

/// How long event history is kept (admins). Servers before 0.19 have no
/// such setting (see [olderServer]).
abstract interface class HistorySource {
  Future<HistorySettings> historySettings();

  /// Keeps history [retentionDays] days (0: as long as the video).
  /// Keeping it for less time can need the user's [password], and [code]
  /// with two-factor sign-in: [PasswordRequired] says so.
  Future<HistorySettings> setHistorySettings(
    int retentionDays, {
    String password,
    String code,
  });
}

/// Incidents: investigations that gather alarms, clips, bookmarks, exports
/// and notes under one title. Everyone can read those about their cameras;
/// operators open, change and close them; admins delete them. Servers
/// before 0.19 have none: their list answers 404 (see
/// [incidentsMissing]).
abstract interface class IncidentSource {
  /// The most recently changed first. [status] is "open" or "closed"
  /// (empty for both); [query] looks in titles, summaries and outcomes,
  /// and "12" or "#12" finds incident 12.
  Future<List<Incident>> incidents({
    String status = '',
    String query = '',
    int limit = 200,
  });

  /// One incident with what it holds.
  Future<Incident> incident(int id);

  /// Opens an incident owned by the user. [priority] 0 takes the highest
  /// of [alarmIds], or normal; each alarm becomes an item.
  Future<Incident> createIncident({
    required String title,
    int priority = 0,
    String summary = '',
    List<int> alarmIds = const [],
  });

  /// Changes the fields given. [status] "closed" closes it, which needs an
  /// [outcome] (now or from before); "open" opens it again. A closed
  /// incident only changes when opened again.
  Future<Incident> updateIncident(
    int id, {
    String? title,
    int? priority,
    String? summary,
    String? owner,
    String? status,
    String? outcome,
  });

  Future<IncidentItem> addIncidentItem(int id, NewIncidentItem item);

  /// Removes an item, only by whoever added it or an admin. Servers after
  /// 0.19.0 ask an admin for the password again before they take out an
  /// alarm or clip someone else added.
  Future<void> removeIncidentItem(
    int id,
    int itemId, {
    String confirmPassword = '',
    String confirmCode = '',
  });

  /// Deletes an incident with its items (admins). Servers after 0.19.0 ask
  /// for the password again when it keeps video.
  Future<void> deleteIncident(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  });

  /// The printable HTML report (operators and admins).
  Future<IncidentReport> incidentReport(int id);
}

/// Whether [e] says the server keeps no incidents, being older than 0.19.
bool incidentsMissing(Object e) =>
    e is ApiException && (e.statusCode == 404 || e.statusCode == 405);

/// A safe file name from a Content-Disposition header's filename, or
/// [fallback]: letters, digits, dots, dashes and underscores only, so it
/// can't point into another folder.
String attachmentName(String? header, String fallback) {
  final m = RegExp(
    r'filename="?([^";]+)"?',
    caseSensitive: false,
  ).firstMatch(header ?? '');
  final name = (m?.group(1) ?? '').trim();
  if (name.isEmpty ||
      name.startsWith('.') ||
      !RegExp(r'^[A-Za-z0-9._-]{1,100}$').hasMatch(name)) {
    return fallback;
  }
  return name;
}

/// Doors of access control systems: everyone sees the doors of their
/// cameras, operators unlock them, admins set them up.
abstract interface class DoorSource {
  Future<List<Door>> doors();

  /// Door events before [before], newest first.
  Future<List<DoorEvent>> doorEvents({
    int? doorId,
    List<String> kinds = const [],
    String person = '',
    DateTime? before,
    int limit = 200,
  });
  Future<DoorEvent> unlockDoor(int id);

  Future<List<AccessSystem>> accessSystems();

  /// Adds a system that sends its events; the result carries its token,
  /// shown once. [silentMinutes] is how often it must send something;
  /// 0 for no check (servers before the check ignore it).
  Future<AccessSystem> addAccessSystem(String name, {int silentMinutes = 0});
  Future<AccessSystem> newAccessToken(int id);
  Future<void> deleteAccessSystem(int id);

  /// Adds a system the server connects to with an integration user.
  Future<AccessSystem> addConnectedSystem({
    required String name,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  });

  /// Changes a system; a blank [password] keeps the saved one.
  /// [silentMinutes] is only for systems that send their events.
  Future<AccessSystem> updateAccessSystem(
    int id, {
    String? name,
    String? address,
    String? username,
    String? password,
    String? clientId,
    bool? disabled,
    int? silentMinutes,
    bool trustNewCertificate = false,
  });

  /// Connects to a system once without saving it. With [id], a blank
  /// [password] uses the saved one.
  Future<AccessTestResult> testAccessSystem({
    int? id,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  });

  /// Changes a door; [unlockUrl] "" removes the unlock address.
  Future<Door> updateDoor(
    int id, {
    String? name,
    List<int>? cameras,
    String? unlockUrl,
  });
  Future<void> deleteDoor(int id);
}

/// The Setup page's admin tools: cameras as devices, email groups and
/// settings backups.
abstract interface class SetupSource {
  /// Scans the server's network for ONVIF cameras.
  Future<List<DiscoveredDevice>> discover();

  /// Reads a camera's network details from the camera itself.
  Future<DeviceDetails> deviceDetails(int cameraId);
  Future<void> rebootCamera(int cameraId);

  /// Changes the camera's own password, and the one the server uses.
  Future<void> setCameraPassword(int cameraId, String password);

  /// Moves a camera onto another device, keeping its name, settings and
  /// recordings.
  Future<Camera> replaceCamera(
    int cameraId, {
    required String address,
    required String username,
    required String password,
  });

  Future<List<EmailGroup>> emailGroups();
  Future<List<EmailGroup>> setEmailGroups(List<EmailGroup> groups);

  /// Named weekly recording plans cameras pick.
  Future<List<RecordingTemplate>> recordingTemplates();

  // Recording schedules and camera changes can keep less video: servers
  // after 0.19.0 may want the admin's password again for them, as
  // [confirmPassword], and the code from their authenticator app as
  // [confirmCode] with two-factor sign-in, unless they signed in moments
  // ago. [PasswordRequired] says so; run them with withIdentity.

  /// Replaces them all. A schedule keeps its cameras when renamed, by its
  /// id. Removing one that cameras use is refused (409, naming them)
  /// unless [reassign] says where they go, by the removed schedule's
  /// name: to another schedule, or "" for each camera's own.
  Future<SavedTemplates> setRecordingTemplates(
    List<RecordingTemplate> templates, {
    Map<String, String> reassign = const {},
    String confirmPassword = '',
    String confirmCode = '',
  });

  /// Puts cameras (all when [cameras] is empty) on the recording
  /// defaults: record on motion, main stream only, the server's motion
  /// detection on, and looking for people and vehicles when the server
  /// can. Returns the cameras changed.
  Future<List<int>> applyRecordingDefaults({
    List<int> cameras = const [],
    String confirmPassword = '',
    String confirmCode = '',
  });

  /// An encrypted settings backup file. Unless the user signed in
  /// moments ago, it needs their [password], and [code] with two-factor
  /// sign-in: [PasswordRequired] says so.
  Future<Uint8List> backup(
    String passphrase, {
    String password = '',
    String code = '',
  });

  /// Checks a backup and has the server use it from its next start;
  /// [restart] restarts the server at once. Servers after 0.19.0 want
  /// the user's [password] again, and [code] with two-factor sign-in,
  /// unless they signed in moments ago: [PasswordRequired] says so.
  Future<({BackupManifest manifest, bool restarting})> restore(
    List<int> file,
    String passphrase, {
    bool restart = false,
    String password = '',
    String code = '',
  });
}

/// Action buttons and external data: everyone lists them, operators press
/// buttons.
abstract interface class ActionSource {
  Future<List<ActionButton>> buttons();

  /// Runs a button's rule; [cameraId] is the tile it was pressed on.
  Future<void> pressButton(int id, {int cameraId = 0});

  /// External data, newest first; [query] looks in text and fields.
  Future<List<DataRecord>> data({
    String query = '',
    int? sourceId,
    int? cameraId,
    DateTime? after,
    DateTime? before,
    int? beforeId,
    int limit = 200,
  });
  Future<List<DataSource>> dataSources();
}

/// The server's recent log, for administrators.
abstract interface class ServerLogSource {
  /// Up to [lines] of the newest log lines, oldest first, keeping only
  /// lines that contain [filter] (case ignored) when it isn't empty.
  Future<List<String>> serverLog({int lines = 500, String filter = ''});
}

/// Server settings for admins: users, rules, integrations and webhooks.
abstract interface class AdminSource {
  /// Whether free-text footage search is ready.
  Future<SearchModelStatus> searchModel();

  /// Starts downloading the free-text search model.
  Future<SearchModelStatus> downloadSearchModel();

  Future<List<UserAccount>> users();

  // Adding, changing and removing users, and signing one out everywhere:
  // servers after 0.19.0 want the admin's password again for these, as
  // [confirmPassword], and the code from their authenticator app as
  // [confirmCode] with two-factor sign-in, unless they signed in moments
  // ago. [PasswordRequired] says so; run them with withIdentity.

  Future<UserAccount> addUser(
    String username,
    String password,
    String role, {
    String confirmPassword = '',
    String confirmCode = '',
  });
  Future<UserAccount> updateUser(
    int id, {
    String? role,
    String? password,
    bool? disabled,

    /// Turns off the user's two-factor sign-in, for a lost phone.
    bool twoFactorOff = false,

    /// When true, sets the user's cameras to [access] (null: all cameras).
    bool setAccess = false,
    CameraAccess? access,
    String confirmPassword = '',
    String confirmCode = '',
  });
  Future<void> deleteUser(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  });

  /// Signs a user out on every device, without changing their account;
  /// returns how many sessions ended. Servers before 0.19 can't (see
  /// [olderServer]).
  Future<int> endUserSessions(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  });
  Future<List<Rule>> rules();

  /// Adds the rule when its id is 0, or replaces it.
  Future<Rule> saveRule(Rule rule);
  Future<void> deleteRule(int id);
  Future<MailSettings> mail();

  /// Saves email settings; an empty [password] keeps the saved one.
  Future<MailSettings> setMail(MailSettings m, {String password = ''});

  /// Sends a test email; returns null when it went, or what went wrong.
  Future<String?> testMail(String to);

  /// Panels, MQTT brokers and other systems that report points.
  Future<List<Integration>> integrations();

  /// Starting line patterns for fire panels.
  Future<List<LinePattern>> firePanelPatterns();

  /// What [patterns] make of a panel line: null if none matches, else a
  /// short description such as "Z7 active (fire)" or "reset".
  Future<String?> testLine(
    List<LinePattern> patterns,
    String kind,
    String line,
  );

  /// Adds the integration when its id is 0, or replaces it; an empty
  /// [password] keeps the saved one unless [clearPassword].
  Future<Integration> saveIntegration(
    Integration i, {
    String password = '',
    bool clearPassword = false,
  });
  Future<void> deleteIntegration(int id);

  /// Replaces an HTTP integration's token, returned in the result.
  Future<Integration> newIntegrationToken(int id);
  Future<List<Point>> points();
  Future<Point> updatePoint(Point p);
  Future<void> deletePoint(int id);

  /// Remote access through a relay.
  Future<RemoteAccess> remote();

  /// Sets the relay; an empty [address] turns remote access off, and an
  /// empty [joinKey] keeps the saved key unless [clearJoinKey]. An
  /// [enrolCode] from the relay's admin page lets the server on without a
  /// join key; it is used once, not saved.
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  });
  Future<List<Webhook>> webhooks();
  Future<Webhook> addWebhook(String url, List<String> events);
  Future<Webhook> setWebhookEnabled(int id, bool enabled);
  Future<void> deleteWebhook(int id);

  /// Sends a test event now; returns null if it was delivered, else why not.
  Future<String?> testWebhook(int id);

  /// Version, disk space and what each camera's recordings take up.
  Future<SystemInfo> systemInfo();
}

/// Talks to one Amax VMS server over HTTPS, accepting only the certificate
/// whose fingerprint was pinned.
///
/// Before a certificate is pinned, a server is reached as the computer's
/// own trust allows, and one it doesn't trust throws
/// [UntrustedCertificate] for the user to check. Once pinned (or through a
/// relay, whose address names the certificate), no certificate authority
/// counts: every connection to the server, for the API, live events, clip
/// exports, playback and live video, must show the pinned certificate,
/// even one a certificate authority the computer trusts signed for it.
class ApiClient
    implements
        VmsSource,
        MapSource,
        PtzSource,
        BookmarkSource,
        ObjectSource,
        TrainingSource,
        DoorSource,
        ExportSource,
        IncidentSource,
        ReportSource,
        HealthSource,
        AuditSource,
        SiteLogSource,
        HistorySource,
        AdminSource,
        TwoFactorSource,
        AlarmResponseSource,
        AlarmLifecycleSource,
        CameraDeviceSource,
        CameraLensSource,
        CameraTurnSource,
        SetupSource,
        ActionSource,
        TileActionSource,
        StreamingSource,
        CameraEncryptionSource,
        ServerLogSource,
        ClockSource,
        CameraNetworkSource,
        EventPrefsSource,
        ActivitySource,
        AlarmPictureSource,
        LiveBoxSource,
        TalkSource,
        AlarmNameSource,
        MotionPreviewSource,
        DeviceListSource,
        RecordingDiskSource,
        SessionSource {
  ApiClient(this.base, {this.pinnedFingerprint, this.tunnel})
    : tlsContext = pinnedFingerprint != null || tunnel != null
          // No trusted roots: every certificate goes to [trusts].
          ? SecurityContext(withTrustedRoots: false)
          : null {
    _http = HttpClient(context: tlsContext)
      ..connectionTimeout = const Duration(seconds: 10)
      ..badCertificateCallback = (cert, host, port) => trusts(cert);
  }

  /// What other TLS connections to the server use with [trusts]: none but
  /// the pinned certificate counts once there is one; null, the
  /// computer's own trust, until then.
  final SecurityContext? tlsContext;

  /// Whether [cert] is the server's pinned certificate (or, through a
  /// relay, the one its address names). Other connections to the server,
  /// such as live video over RTSPS, check it the same way.
  bool trusts(X509Certificate cert) {
    final fp = certificateFingerprint(cert);
    if (fp == pinnedFingerprint) return true;
    // Through a relay, the address itself names the server's certificate.
    if (tunnel?.address.matches(fp) ?? false) return true;
    _lastRejected = fp;
    return false;
  }

  final Uri base;

  /// The relay the server is reached through, or null on its own network.
  final RelayTunnel? tunnel;

  /// The trusted certificate's fingerprint, or null before the first connection.
  final String? pinnedFingerprint;

  /// The session token, set by [login].
  String? token;

  /// The logged-in username, set by [login]. The media server takes it
  /// with the session token as the password.
  String? username;

  late final HttpClient _http;
  String? _lastRejected;

  /// How long an answer from the API may take to start, and then go
  /// without a byte.
  Duration requestTimeout = const Duration(seconds: 45);

  /// How long live events may go without a byte before the connection is
  /// taken as dead.
  Duration eventsIdle = const Duration(seconds: 60);

  /// True once the server turned the session token down: it expired, or
  /// the user was signed out elsewhere. [onSessionEnded] says so once, so
  /// the app can ask the user to sign in again.
  bool sessionEnded = false;
  final _ended = StreamController<void>.broadcast();
  Stream<void> get onSessionEnded => _ended.stream;

  /// Notes a 401 from the API. Signing in and out answer 401 for other
  /// reasons, and without a token there is no session to end.
  void _refused(String path) {
    if (token == null || path.startsWith('/api/v1/auth/')) return;
    markSessionEnded();
  }

  /// Notes that the server turned the session down; says so once.
  void markSessionEnded() {
    if (sessionEnded) return;
    sessionEnded = true;
    if (!_ended.isClosed) _ended.add(null);
  }

  Future<bool>? _checkingSignIn;

  /// Whether the server still takes this sign-in, asked with a small API
  /// call: false once the API answers 401, which also ends the session
  /// (see [onSessionEnded]). Live video asks when the media server turns
  /// a stream down, as it does the same way when it is busy and when the
  /// sign-in has ended. Any other failure counts as still signed in.
  /// Views asking at once share one call.
  Future<bool> stillSignedIn() {
    if (sessionEnded) return Future.value(false);
    return _checkingSignIn ??= () async {
      try {
        await _request('GET', '/api/v1/status');
      } catch (_) {
        // A 401 ended the session; anything else says nothing about it.
      } finally {
        _checkingSignIn = null;
      }
      return !sessionEnded;
    }();
  }

  Future<dynamic> _request(
    String method,
    String path, {
    Object? body,
    Map<String, String> headers = const {},
    ApiException? Function(int status, Object? json)? refused,
    void Function(int status)? onStatus,
  }) async {
    HttpClientRequest? sent;
    try {
      // The answer has [requestTimeout] to start, and fails once nothing
      // more has come for as long: one that stops part way would otherwise
      // never end, and hold up whatever waits for it. A large one over a
      // slow link still arrives while it keeps coming.
      final res = await () async {
        final req = sent = await _http.openUrl(method, base.resolve(path));
        req.headers.set(HttpHeaders.acceptHeader, 'application/json');
        if (token != null) {
          req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
        }
        headers.forEach(req.headers.set);
        if (body != null) {
          req.headers.contentType = ContentType.json;
          req.write(jsonEncode(body));
        }
        return req.close();
      }().timeout(requestTimeout);
      final status = res.statusCode;
      final text = utf8.decode(await _body(res));
      dynamic json;
      try {
        json = text.isEmpty ? null : jsonDecode(text);
      } on FormatException {
        // An error page that isn't JSON, such as an older server's "404
        // page not found", still reads as the status it came with.
        if (status < 400) rethrow;
      }
      if (status >= 400) {
        final err = refused?.call(status, json) ?? apiError(status, json);
        if (status == 401 &&
            err is! PasswordRequired &&
            err is! TwoFactorRequired) {
          _refused(path);
        }
        throw err;
      }
      onStatus?.call(status);
      return json;
    } on TimeoutException {
      // Close the connection, so a stalled answer doesn't linger.
      sent?.abort();
      rethrow;
    } on HandshakeException {
      final fp = _lastRejected;
      if (fp != null && tunnel != null) {
        throw const ApiException(
          0,
          'The server behind this relay address is not the one it names. '
          'Check the address.',
        );
      }
      if (fp != null) {
        throw UntrustedCertificate(fp, changed: pinnedFingerprint != null);
      }
      rethrow;
    } on IOException {
      final why = tunnel?.lastError;
      if (why != null) {
        throw ApiException(
          0,
          'Cannot reach the server through the relay: $why',
        );
      }
      rethrow;
    }
  }

  /// The user's [password] and [code], for a change the server wants them
  /// again for, in the headers servers after 0.19.0 read them from when
  /// the body holds something else. Base64url, so any password fits.
  /// Older servers ignore them. None when there is no password yet.
  static Map<String, String> _confirmHeaders(String password, String code) => {
    if (password.isNotEmpty)
      'X-Confirm-Password': base64Url.encode(utf8.encode(password)),
    if (code.trim().isNotEmpty) 'X-Confirm-Code': code.trim(),
  };

  /// What the app calls itself when it signs in, in the X-Amax-Client
  /// header, such as "Amax app 0.22; Windows", for the list of who is
  /// signed in. Release builds are given their version
  /// (`--dart-define=AMAX_VERSION=v0.22.0`); other builds leave it out.
  static String clientName = appClientName(
    const String.fromEnvironment('AMAX_VERSION'),
    _platformName(),
  );

  /// The computer's name, sent at sign-in for the same list; empty where
  /// the system gives none (phones say "localhost").
  static String deviceName = _computerName();

  static String _platformName() {
    if (Platform.isWindows) return 'Windows';
    if (Platform.isMacOS) return 'macOS';
    if (Platform.isLinux) return 'Linux';
    if (Platform.isAndroid) return 'Android';
    if (Platform.isIOS) return 'iOS';
    return Platform.operatingSystem;
  }

  static String _computerName() {
    try {
      final n = Platform.localHostname.trim();
      return n.toLowerCase() == 'localhost' ? '' : n;
    } catch (_) {
      return '';
    }
  }

  /// Logs in and keeps the session token for later calls. Throws
  /// [TwoFactorRequired] when the user also needs an authenticator [code].
  Future<User> login(String username, String password, {String? code}) async {
    final j = await _request(
      'POST',
      '/api/v1/auth/login',
      body: {
        'username': username,
        'password': password,
        'code': ?code,
        if (deviceName.isNotEmpty) 'device': deviceName,
      },
      headers: {'X-Amax-Client': clientName},
    );
    token = j['token'] as String;
    final user = User.fromJson(j['user'] as Map<String, dynamic>);
    this.username = user.username;
    return user;
  }

  /// Whether the server still needs its first-run setup, and the disks
  /// it can record onto. Servers older than 0.15 have no setup: they
  /// answer as already set up.
  Future<SetupInfo> setupInfo() async {
    try {
      return SetupInfo.fromJson(
        await _request('GET', '/api/v1/setup') as Map<String, dynamic>,
      );
    } on ApiException catch (e) {
      if (e.statusCode == 404) return const SetupInfo(needed: false);
      rethrow;
    }
  }

  /// Sets a new server up: makes the first admin account, signs in as it
  /// and puts recordings in [recordings] (empty: the server's data
  /// folder). [code] is the setup code, needed from another computer.
  Future<SetupResult> runSetup({
    required String username,
    required String password,
    String code = '',
    String recordings = '',
  }) async {
    final j = await _request(
      'POST',
      '/api/v1/setup',
      body: {
        'username': username,
        'password': password,
        'code': code,
        'recordings': recordings,
        if (deviceName.isNotEmpty) 'device': deviceName,
      },
      headers: {'X-Amax-Client': clientName},
    );
    token = j['token'] as String;
    final user = User.fromJson(j['user'] as Map<String, dynamic>);
    this.username = user.username;
    return SetupResult(user, restarting: j['restarting'] == true);
  }

  /// The server's version, such as "0.22.0", from GET /api/v1/health,
  /// which every server answers; empty when it gives none. A release
  /// server says the tag it was built from, such as "v0.22.0": the "v" is
  /// left out, as in the app's own version.
  Future<String> serverVersion() async {
    final j = await _request('GET', '/api/v1/health');
    final v = j is Map ? (j['version'] as String? ?? '').trim() : '';
    return v.startsWith('v') ? v.substring(1) : v;
  }

  /// Waits for the server to answer again after it restarts, up to
  /// [limit]. Returns false if it doesn't.
  Future<bool> waitUntilUp({
    Duration limit = const Duration(seconds: 90),
  }) async {
    final end = DateTime.now().add(limit);
    // Give it time to stop first.
    await Future<void>.delayed(const Duration(seconds: 3));
    while (DateTime.now().isBefore(end)) {
      try {
        await _request('GET', '/api/v1/health');
        return true;
      } catch (_) {
        await Future<void>.delayed(const Duration(seconds: 2));
      }
    }
    return false;
  }

  /// Changes the user's own password. Every other session of theirs ends;
  /// this client gets a new token and stays signed in. Servers after
  /// 0.19.0 also want the [code] from the authenticator app of a user
  /// with two-factor sign-in: [TwoFactorRequired] says so.
  Future<void> changePassword(
    String current,
    String newPassword, {
    String code = '',
  }) async {
    final j = await _request(
      'POST',
      '/api/v1/me/password',
      body: {
        'current': current,
        'new': newPassword,
        if (code.trim().isNotEmpty) 'code': code.trim(),
      },
    );
    token = j['token'] as String;
  }

  @override
  Future<List<UserAccount>> users() async {
    final j = await _request('GET', '/api/v1/users');
    return [
      for (final u in (j['users'] as List? ?? const []))
        UserAccount.fromJson(u as Map<String, dynamic>),
    ];
  }

  @override
  Future<UserAccount> addUser(
    String username,
    String password,
    String role, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async => UserAccount.fromJson(
    await _request(
      'POST',
      '/api/v1/users',
      body: {'username': username, 'password': password, 'role': role},
      headers: _confirmHeaders(confirmPassword, confirmCode),
    ) as Map<String, dynamic>,
  );

  @override
  Future<List<Rule>> rules() async {
    final j = await _request('GET', '/api/v1/rules') as Map<String, dynamic>;
    return [
      for (final r in (j['rules'] as List? ?? const []))
        Rule.fromJson(r as Map<String, dynamic>),
    ];
  }

  @override
  Future<Rule> saveRule(Rule rule) async => Rule.fromJson(
    await _request(
      rule.id == 0 ? 'POST' : 'PUT',
      rule.id == 0 ? '/api/v1/rules' : '/api/v1/rules/${rule.id}',
      body: rule.toJson(),
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteRule(int id) => _request('DELETE', '/api/v1/rules/$id');

  @override
  Future<List<ActionButton>> buttons() async {
    final j = await _request('GET', '/api/v1/buttons') as Map<String, dynamic>;
    return [
      for (final b in (j['buttons'] as List? ?? const []))
        ActionButton.fromJson(b as Map<String, dynamic>),
    ];
  }

  @override
  Future<void> pressButton(int id, {int cameraId = 0}) => _request(
    'POST',
    '/api/v1/buttons/$id/press',
    body: {if (cameraId != 0) 'camera_id': cameraId},
  );

  @override
  Future<List<DataRecord>> data({
    String query = '',
    int? sourceId,
    int? cameraId,
    DateTime? after,
    DateTime? before,
    int? beforeId,
    int limit = 200,
  }) async {
    final q = {
      if (query.trim().isNotEmpty) 'q': query.trim(),
      if (sourceId != null) 'source': '$sourceId',
      if (cameraId != null) 'camera': '$cameraId',
      if (after != null) 'after': after.toUtc().toIso8601String(),
      if (before != null) 'before': before.toUtc().toIso8601String(),
      if (beforeId != null) 'before_id': '$beforeId',
      'limit': '$limit',
    };
    final j = await _request(
      'GET',
      Uri(path: '/api/v1/data', queryParameters: q).toString(),
    ) as Map<String, dynamic>;
    return [
      for (final r in (j['records'] as List? ?? const []))
        DataRecord.fromJson(r as Map<String, dynamic>),
    ];
  }

  @override
  Future<List<DataSource>> dataSources() async {
    final j =
        await _request('GET', '/api/v1/data/sources') as Map<String, dynamic>;
    return [
      for (final s in (j['sources'] as List? ?? const []))
        DataSource.fromJson(s as Map<String, dynamic>),
    ];
  }

  @override
  Future<List<Door>> doors() async {
    final j = await _request('GET', '/api/v1/doors');
    return [
      for (final d in (j['doors'] as List? ?? const []))
        Door.fromJson(d as Map<String, dynamic>),
    ];
  }

  @override
  Future<List<DoorEvent>> doorEvents({
    int? doorId,
    List<String> kinds = const [],
    String person = '',
    DateTime? before,
    int limit = 200,
  }) async {
    final q = {
      if (doorId != null) 'door': '$doorId',
      if (kinds.isNotEmpty) 'kind': kinds,
      if (person.isNotEmpty) 'person': person,
      if (before != null) 'before': before.toUtc().toIso8601String(),
      'limit': '$limit',
    };
    final j = await _request(
      'GET',
      Uri(path: '/api/v1/doors/events', queryParameters: q).toString(),
    );
    return [
      for (final e in (j['events'] as List? ?? const []))
        DoorEvent.fromJson(e as Map<String, dynamic>),
    ];
  }

  @override
  Future<DoorEvent> unlockDoor(int id) async => DoorEvent.fromJson(
    await _request('POST', '/api/v1/doors/$id/unlock') as Map<String, dynamic>,
  );

  @override
  Future<List<AccessSystem>> accessSystems() async {
    final j = await _request('GET', '/api/v1/access/systems');
    return [
      for (final a in (j['systems'] as List? ?? const []))
        AccessSystem.fromJson(a as Map<String, dynamic>),
    ];
  }

  @override
  Future<AccessSystem> addAccessSystem(
    String name, {
    int silentMinutes = 0,
  }) async => AccessSystem.fromJson(
    await _request(
      'POST',
      '/api/v1/access/systems',
      body: {'name': name, 'silent_minutes': silentMinutes},
    ) as Map<String, dynamic>,
  );

  @override
  Future<AccessSystem> newAccessToken(int id) async => AccessSystem.fromJson(
    await _request('POST', '/api/v1/access/systems/$id/token')
        as Map<String, dynamic>,
  );

  @override
  Future<void> deleteAccessSystem(int id) =>
      _request('DELETE', '/api/v1/access/systems/$id');

  @override
  Future<AccessSystem> addConnectedSystem({
    required String name,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  }) async => AccessSystem.fromJson(
    await _request(
      'POST',
      '/api/v1/access/systems',
      body: {
        'name': name,
        'kind': kind,
        'address': address,
        'username': username,
        'password': password,
        if (clientId.isNotEmpty) 'client_id': clientId,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<AccessSystem> updateAccessSystem(
    int id, {
    String? name,
    String? address,
    String? username,
    String? password,
    String? clientId,
    bool? disabled,
    int? silentMinutes,
    bool trustNewCertificate = false,
  }) async => AccessSystem.fromJson(
    await _request(
      'PATCH',
      '/api/v1/access/systems/$id',
      body: {
        'name': ?name,
        'address': ?address,
        'username': ?username,
        if (password != null && password.isNotEmpty) 'password': password,
        'client_id': ?clientId,
        'disabled': ?disabled,
        'silent_minutes': ?silentMinutes,
        if (trustNewCertificate) 'trust_new_certificate': true,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<AccessTestResult> testAccessSystem({
    int? id,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  }) async => AccessTestResult.fromJson(
    await _request(
      'POST',
      '/api/v1/access/systems/test',
      body: {
        'id': ?id,
        'kind': kind,
        'address': address,
        'username': username,
        'password': password,
        'client_id': clientId,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<Door> updateDoor(
    int id, {
    String? name,
    List<int>? cameras,
    String? unlockUrl,
  }) async => Door.fromJson(
    await _request(
      'PATCH',
      '/api/v1/doors/$id',
      body: {'name': ?name, 'cameras': ?cameras, 'unlock_url': ?unlockUrl},
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteDoor(int id) => _request('DELETE', '/api/v1/doors/$id');

  @override
  Future<MailSettings> mail() async => MailSettings.fromJson(
    await _request('GET', '/api/v1/mail') as Map<String, dynamic>,
  );

  @override
  Future<MailSettings> setMail(MailSettings m, {String password = ''}) async =>
      MailSettings.fromJson(
        await _request(
          'PUT',
          '/api/v1/mail',
          body: {
            'host': m.host,
            'port': m.port,
            'security': m.security,
            'username': m.username,
            'password': password,
            'from': m.from,
            // Leaving the user name empty means no sign-in, so no password.
            'clear_password': m.username.isEmpty,
          },
        ) as Map<String, dynamic>,
      );

  @override
  Future<List<Integration>> integrations() async => [
    for (final j in await _request('GET', '/api/v1/integrations') as List)
      Integration.fromJson(j as Map<String, dynamic>),
  ];

  @override
  Future<List<LinePattern>> firePanelPatterns() async {
    final j = await _request(
      'GET',
      '/api/v1/integrations/presets',
    ) as Map<String, dynamic>;
    return [
      for (final p in j['fire_panel_patterns'] as List? ?? const [])
        LinePattern.fromJson(p as Map<String, dynamic>),
    ];
  }

  @override
  Future<String?> testLine(
    List<LinePattern> patterns,
    String kind,
    String line,
  ) async {
    final j = await _request(
      'POST',
      '/api/v1/integrations/test-line',
      body: {
        'patterns': [for (final p in patterns) p.toJson()],
        'kind': kind,
        'line': line,
      },
    ) as Map<String, dynamic>;
    if (j['matched'] != true) return null;
    if (j['reset'] == true) return 'reset';
    return '${j['point']} ${j['state']} (${j['kind']})';
  }

  @override
  Future<Integration> saveIntegration(
    Integration i, {
    String password = '',
    bool clearPassword = false,
  }) async => Integration.fromJson(
    await _request(
      i.id == 0 ? 'POST' : 'PUT',
      i.id == 0 ? '/api/v1/integrations' : '/api/v1/integrations/${i.id}',
      body: {
        ...i.toJson(password: password),
        'clear_password': clearPassword,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteIntegration(int id) =>
      _request('DELETE', '/api/v1/integrations/$id');

  @override
  Future<Integration> newIntegrationToken(int id) async => Integration.fromJson(
    await _request('POST', '/api/v1/integrations/$id/token')
        as Map<String, dynamic>,
  );

  @override
  Future<List<Point>> points() async => [
    for (final j in await _request('GET', '/api/v1/points') as List)
      Point.fromJson(j as Map<String, dynamic>),
  ];

  @override
  Future<Point> updatePoint(Point p) async => Point.fromJson(
    await _request(
      'PUT',
      '/api/v1/points/${p.id}',
      body: {'name': p.name, 'kind': p.kind, 'cameras': p.cameras},
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deletePoint(int id) => _request('DELETE', '/api/v1/points/$id');

  @override
  Future<RemoteAccess> remote() async => RemoteAccess.fromJson(
    await _request('GET', '/api/v1/remote') as Map<String, dynamic>,
  );

  @override
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  }) async => RemoteAccess.fromJson(
    await _request(
      'PUT',
      '/api/v1/remote',
      body: {
        'address': address,
        'join_key': joinKey,
        'clear_join_key': clearJoinKey,
        if (enrolCode.isNotEmpty) 'enrol_code': enrolCode,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<String?> testMail(String to) async {
    final j = await _request(
      'POST',
      '/api/v1/mail/test',
      body: {'to': to},
    ) as Map<String, dynamic>;
    return j['ok'] == true ? null : (j['error'] as String? ?? 'It did not go');
  }

  @override
  Future<UserAccount> updateUser(
    int id, {
    String? role,
    String? password,
    bool? disabled,
    bool twoFactorOff = false,
    bool setAccess = false,
    CameraAccess? access,
    String confirmPassword = '',
    String confirmCode = '',
  }) async => UserAccount.fromJson(
    await _request(
      'PATCH',
      '/api/v1/users/$id',
      body: {
        'role': ?role,
        'password': ?password,
        'disabled': ?disabled,
        if (twoFactorOff) 'two_factor': false,
        if (setAccess) 'camera_access': access?.toJson(),
      },
      headers: _confirmHeaders(confirmPassword, confirmCode),
    ) as Map<String, dynamic>,
  );

  @override
  Future<TwoFactorSetup> setupTwoFactor(
    String password, {
    String code = '',
  }) async {
    final j = await _request(
      'POST',
      '/api/v1/me/two-factor/setup',
      body: {'password': password, if (code.isNotEmpty) 'code': code},
    );
    return (secret: j['secret'] as String, uri: j['uri'] as String);
  }

  @override
  Future<void> enableTwoFactor(String code) =>
      _request('POST', '/api/v1/me/two-factor/enable', body: {'code': code});

  @override
  Future<void> disableTwoFactor(String code) =>
      _request('POST', '/api/v1/me/two-factor/disable', body: {'code': code});

  @override
  Future<void> deleteUser(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => _request(
    'DELETE',
    '/api/v1/users/$id',
    headers: _confirmHeaders(confirmPassword, confirmCode),
  );

  @override
  Future<int> endUserSessions(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async => _sessionCount(
    await _request(
      'DELETE',
      '/api/v1/users/$id/sessions',
      headers: _confirmHeaders(confirmPassword, confirmCode),
    ),
  );

  /// Signs the user out on every other device; this one stays signed in.
  /// Returns how many sessions ended. Servers before 0.19 can't (see
  /// [olderServer]).
  Future<int> endOtherSessions() async =>
      _sessionCount(await _request('DELETE', '/api/v1/me/sessions'));

  static int _sessionCount(Object? j) =>
      j is Map && j['ended'] is num ? (j['ended'] as num).toInt() : 0;

  @override
  Future<List<SignedInSession>> signedInSessions() async {
    final j = await _request('GET', '/api/v1/sessions');
    return [
      for (final s in (j is Map ? j['sessions'] as List? : null) ?? const [])
        if (s is Map) SignedInSession.fromJson(s.cast<String, dynamic>()),
    ];
  }

  @override
  Future<int> endSessions({
    List<String> ids = const [],
    bool allButMe = false,
    String password = '',
    String code = '',
  }) async => _sessionCount(
    await _request(
      'POST',
      '/api/v1/sessions/end',
      body: allButMe ? {'all_but_me': true} : {'ids': ids},
      headers: _confirmHeaders(password, code),
    ),
  );

  @override
  Future<List<Webhook>> webhooks() async {
    final j = await _request('GET', '/api/v1/webhooks');
    return [
      for (final w in (j['webhooks'] as List? ?? const []))
        Webhook.fromJson(w as Map<String, dynamic>),
    ];
  }

  @override
  Future<Webhook> addWebhook(String url, List<String> events) async =>
      Webhook.fromJson(
        await _request(
          'POST',
          '/api/v1/webhooks',
          body: {'url': url, 'events': events},
        ) as Map<String, dynamic>,
      );

  @override
  Future<Webhook> setWebhookEnabled(int id, bool enabled) async =>
      Webhook.fromJson(
        await _request(
          'PATCH',
          '/api/v1/webhooks/$id',
          body: {'enabled': enabled},
        ) as Map<String, dynamic>,
      );

  @override
  Future<void> deleteWebhook(int id) =>
      _request('DELETE', '/api/v1/webhooks/$id');

  @override
  Future<String?> testWebhook(int id) async {
    try {
      await _request('POST', '/api/v1/webhooks/$id/test');
      return null;
    } on ApiException catch (e) {
      return e.message;
    }
  }

  @override
  Future<List<String>> serverLog({int lines = 500, String filter = ''}) async {
    final q = Uri(
      queryParameters: {
        'lines': '$lines',
        if (filter.trim().isNotEmpty) 'filter': filter.trim(),
      },
    ).query;
    final j = await _request('GET', '/api/v1/system/log?$q') as Map;
    return [for (final l in (j['lines'] as List? ?? const [])) l as String];
  }

  @override
  Future<AuditPage> auditPage(
    AuditQuery query, {
    int? beforeId,
    int limit = 200,
  }) async {
    final j = await _request(
      'GET',
      Uri(
        path: '/api/v1/audit',
        queryParameters: query.toQuery(beforeId: beforeId, limit: limit),
      ).toString(),
    );
    return AuditPage.fromJson(j is Map ? j.cast<String, dynamic>() : const {});
  }

  @override
  Future<CsvFile> auditCsv(AuditQuery query) =>
      _csv('/api/v1/audit.csv', query.toQuery(), 'audit.csv');

  @override
  Future<LogPage> logsPage(
    LogQuery query, {
    String? beforeId,
    int limit = 200,
  }) async {
    final j = await _request(
      'GET',
      Uri(
        path: '/api/v1/logs',
        queryParameters: query.toQuery(beforeId: beforeId, limit: limit),
      ).toString(),
    );
    return LogPage.fromJson(j is Map ? j.cast<String, dynamic>() : const {});
  }

  @override
  Future<CsvFile> logsCsv(LogQuery query) =>
      _csv('/api/v1/logs.csv', query.toQuery(), 'logs.csv');

  @override
  Future<AuditSettings> auditSettings() async {
    final j = await _request('GET', '/api/v1/audit/settings');
    return AuditSettings.fromJson(
      j is Map ? j.cast<String, dynamic>() : const {},
    );
  }

  @override
  Future<AuditSettings> setAuditSettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) async {
    final j = await _request(
      'PUT',
      '/api/v1/audit/settings',
      body: {
        'retention_days': retentionDays,
        if (password.isNotEmpty) 'password': password,
        if (code.trim().isNotEmpty) 'code': code.trim(),
      },
    );
    return AuditSettings.fromJson(
      j is Map ? j.cast<String, dynamic>() : const {},
    );
  }

  @override
  Future<HistorySettings> historySettings() async {
    final j = await _request('GET', '/api/v1/history/settings');
    return HistorySettings.fromJson(
      j is Map ? j.cast<String, dynamic>() : const {},
    );
  }

  @override
  Future<HistorySettings> setHistorySettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) async {
    final j = await _request(
      'PUT',
      '/api/v1/history/settings',
      body: {
        'retention_days': retentionDays,
        if (password.isNotEmpty) 'password': password,
        if (code.trim().isNotEmpty) 'code': code.trim(),
      },
    );
    return HistorySettings.fromJson(
      j is Map ? j.cast<String, dynamic>() : const {},
    );
  }

  @override
  Future<AlarmReport> alarmReport(ReportQuery query) async {
    final q = query.toQuery();
    final j = await _request(
      'GET',
      Uri(
        path: '/api/v1/reports/alarms',
        queryParameters: q.isEmpty ? null : q,
      ).toString(),
    );
    if (j is! Map) {
      throw const FormatException('The alarm report is not a JSON object.');
    }
    return AlarmReport.fromJson(j.cast<String, dynamic>());
  }

  @override
  Future<CsvFile> alarmReportCsv(ReportQuery query) =>
      _csv('/api/v1/reports/alarms.csv', query.toQuery(), 'alarms.csv');

  @override
  Future<void> acceptClock({String password = '', String code = ''}) =>
      _request(
        'POST',
        '/api/v1/system/clock/accept',
        body: {
          if (password.isNotEmpty) 'password': password,
          if (code.trim().isNotEmpty) 'code': code.replaceAll(' ', ''),
        },
      );

  @override
  Future<HealthOverview> healthOverview() async {
    final j = await _request('GET', '/api/v1/health/overview');
    if (j is! Map) {
      throw const FormatException('The health overview is not a JSON object.');
    }
    return HealthOverview.fromJson(j.cast<String, dynamic>());
  }

  @override
  Future<SearchModelStatus> searchModel() async => SearchModelStatus.fromJson(
    await _request('GET', '/api/v1/ai/search-model') as Map<String, dynamic>,
  );

  @override
  Future<SearchModelStatus> downloadSearchModel() async =>
      SearchModelStatus.fromJson(
        await _request('POST', '/api/v1/ai/search-model/download')
            as Map<String, dynamic>,
      );

  @override
  Future<StreamingInfo> streaming() async => StreamingInfo.fromJson(
    await _request('GET', '/api/v1/streaming') as Map<String, dynamic>,
  );

  @override
  Future<StreamLimits> setStreamLimits(StreamLimits limits) async =>
      StreamLimits.fromJson(
        await _request('PUT', '/api/v1/streaming', body: limits.toJson())
            as Map<String, dynamic>,
      );

  @override
  Future<Camera> setCameraEncryption(
    int cameraId, {
    required bool video,
  }) async => Camera.fromJson(
    await _request(
      'POST',
      '/api/v1/cameras/$cameraId/encryption',
      body: {'video': video},
    ) as Map<String, dynamic>,
  );

  @override
  Future<SystemInfo> systemInfo() async => SystemInfo.fromJson(
    await _request('GET', '/api/v1/system') as Map<String, dynamic>,
  );

  /// A recording disks request, with a refusal read as [DiskRefused].
  Future<dynamic> _disks(
    String method,
    String path, {
    Object? body,
    Map<String, String> headers = const {},
    void Function(int status)? onStatus,
  }) => _request(
    method,
    path,
    body: body,
    headers: headers,
    onStatus: onStatus,
    refused: (status, json) {
      // The step-up and an older server's 404 read as always.
      final plain = apiError(status, json);
      if (plain is PasswordRequired ||
          plain is TwoFactorRequired ||
          plain is NotOnServer) {
        return plain;
      }
      return DiskRefused.fromJson(status, json);
    },
  );

  @override
  Future<RecordingDisks> recordingDisks() async => RecordingDisks.fromJson(
    await _disks('GET', '/api/v1/recording-disks') as Map<String, dynamic>,
  );

  @override
  Future<RecordingDiskDetail> recordingDisk(int id) async =>
      RecordingDiskDetail.fromJson(
        await _disks('GET', '/api/v1/recording-disks/$id')
            as Map<String, dynamic>,
      );

  @override
  Future<List<DiskVolume>> recordingDiskVolumes() async {
    final j = await _disks('GET', '/api/v1/recording-disks/volumes');
    return [
      if (j is Map && j['volumes'] is List)
        for (final v in j['volumes'] as List)
          if (v is Map) DiskVolume.fromJson(v.cast<String, dynamic>()),
    ];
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
    var status = 201;
    final j = await _disks(
      'POST',
      '/api/v1/recording-disks',
      body: {
        'path': path,
        if (label.trim().isNotEmpty) 'label': label.trim(),
        'reserve_gb': ?reserveGb,
        if (adopt) 'adopt': true,
      },
      headers: _confirmHeaders(confirmPassword, confirmCode),
      onStatus: (s) => status = s,
    ) as Map<String, dynamic>;
    return (status: status, disk: RecordingDisk.fromJson(j));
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
  }) async => RecordingDisk.fromJson(
    await _disks(
      'PATCH',
      '/api/v1/recording-disks/$id',
      body: {
        'label': ?label,
        'mode': ?mode,
        if (setReserve) 'reserve_gb': reserveGb,
        if (useFound) 'use_found': true,
      },
      headers: _confirmHeaders(confirmPassword, confirmCode),
    ) as Map<String, dynamic>,
  );

  @override
  Future<DiskRemoved> removeRecordingDisk(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    final j =
        await _disks(
          'DELETE',
          '/api/v1/recording-disks/$id',
          headers: _confirmHeaders(confirmPassword, confirmCode),
        ) as Map<String, dynamic>? ??
        const {};
    return (
      id: (j['id'] as num?)?.toInt() ?? id,
      label: j['label'] as String? ?? '',
      path: j['path'] as String? ?? '',
      recordingsBytes: (j['recordings_bytes'] as num?)?.toInt() ?? 0,
      oldest: DateTime.tryParse(j['oldest'] as String? ?? '')?.toLocal(),
      newest: DateTime.tryParse(j['newest'] as String? ?? '')?.toLocal(),
    );
  }

  Future<void> logout() async {
    try {
      await _request('POST', '/api/v1/auth/logout');
    } finally {
      token = null;
    }
  }

  @override
  Future<List<Camera>> cameras() async {
    final j = await _request('GET', '/api/v1/cameras');
    return [
      for (final c in (j['cameras'] as List? ?? const []))
        Camera.fromJson(c as Map<String, dynamic>),
    ];
  }

  @override
  Future<ServerStatus> status() async =>
      ServerStatus.fromJson(await _request('GET', '/api/v1/status'));

  @override
  Future<Map<int, List<LiveBox>>> liveBoxes() async =>
      liveBoxesFromJson(await _request('GET', '/api/v1/analytics/live'));

  /// Live events until the connection drops; the caller reconnects.
  ///
  /// The server sends a comment every 25 seconds while it has nothing to
  /// say. A connection that brings nothing at all, not even those, for
  /// [eventsIdle] is taken as dead and the stream fails with a
  /// [TimeoutException]: a link that broke without either end noticing
  /// (a pulled cable, a Wi-Fi, VPN or relay drop, a server that lost
  /// power) otherwise stays open and silent for good.
  ///
  /// When the reader stops, the connection closes, also while it is still
  /// being made, and whatever happens to it afterwards is nobody's error.
  ///
  /// [onOpen] runs once the server has answered with the stream, unless
  /// the reader stopped first.
  @override
  Stream<VmsEvent> events({void Function()? onOpen}) {
    // Not a generator: one that stops while it waits for the answer never
    // reads it, so the connection would stay open with nobody reading it,
    // and a failure after that would be reported as nobody's.
    HttpClientRequest? req;
    StreamSubscription<VmsEvent>? read;
    var stopped = false;
    late final StreamController<VmsEvent> out;
    void fail(Object e, StackTrace s) {
      if (stopped || out.isClosed) return;
      out.addError(e, s);
      out.close();
    }

    Future<void> open() async {
      final r = req = await _http.openUrl(
        'GET',
        base.resolve('/api/v1/events'),
      );
      if (stopped) {
        r.abort();
        return;
      }
      r.headers.set(HttpHeaders.acceptHeader, 'text/event-stream');
      r.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
      final HttpClientResponse res;
      try {
        res = await r.close().timeout(eventsIdle);
      } on TimeoutException {
        r.abort();
        rethrow;
      }
      if (stopped) {
        r.abort();
        return;
      }
      if (res.statusCode != 200) {
        await res.drain<void>();
        if (res.statusCode == 401) _refused('/api/v1/events');
        throw ApiException(res.statusCode, 'Live events are not available.');
      }
      // Every piece read counts, the pings too, before the comments are
      // taken out. Failing ends the read, which closes the connection.
      read = parseSse(res.timeout(eventsIdle))
          .expand((m) {
            try {
              return [
                VmsEvent.fromJson(jsonDecode(m.data) as Map<String, dynamic>),
              ];
            } on FormatException {
              // Skip anything that isn't an event.
              return const <VmsEvent>[];
            }
          })
          .listen(
            out.add,
            onError: (Object e, StackTrace s) {
              read?.cancel();
              fail(e, s);
            },
            onDone: out.close,
          );
      onOpen?.call();
    }

    out = StreamController<VmsEvent>(
      onListen: () async {
        try {
          await open();
        } catch (e, s) {
          fail(e, s);
        }
      },
      onPause: () => read?.pause(),
      onResume: () => read?.resume(),
      onCancel: () {
        stopped = true;
        // Closes the connection, made or still being made.
        req?.abort();
        return read?.cancel();
      },
    );
    return out.stream;
  }

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async {
    final q = {
      if (cameraId != null) 'camera': '$cameraId',
      if (after != null) 'after': after.toUtc().toIso8601String(),
      if (olderThan != null) ...{
        'before': olderThan.wire,
        if (olderThan.id > 0) 'before_id': '${olderThan.id}',
      } else if (before != null)
        'before': before.toUtc().toIso8601String(),
      if (unacked) 'unacked': 'true',
      if (byPriority) 'sort': 'priority',
      if (minPriority > 1) 'priority_min': '${min(minPriority, 4)}',
      if (state.isNotEmpty) 'state': state,
      if (claimed.isNotEmpty) 'claimed': claimed,
      'limit': '$limit',
    };
    final j = await _request(
      'GET',
      Uri(path: '/api/v1/alarms', queryParameters: q).toString(),
    );
    return [
      for (final a in (j['alarms'] as List? ?? const []))
        Alarm.fromJson(a as Map<String, dynamic>),
    ];
  }

  @override
  Future<MotionLevel> startMotionPreview(int cameraId, Analytics draft) async =>
      MotionLevel.fromJson(
        await _request(
          'POST',
          '/api/v1/cameras/$cameraId/motion/preview',
          body: draft.toJson(),
        ) as Map<String, dynamic>,
      );

  @override
  Future<MotionLevel> motionPreview(int cameraId) async => MotionLevel.fromJson(
    await _request('GET', '/api/v1/cameras/$cameraId/motion/preview')
        as Map<String, dynamic>,
  );

  @override
  Future<void> stopMotionPreview(int cameraId) =>
      _request('DELETE', '/api/v1/cameras/$cameraId/motion/preview');

  @override
  Future<List<AlarmName>> alarmNames({
    int? cameraId,
    DateTime? after,
    DateTime? before,
  }) async {
    final q = {
      if (cameraId != null) 'camera': '$cameraId',
      if (after != null) 'after': after.toUtc().toIso8601String(),
      if (before != null) 'before': before.toUtc().toIso8601String(),
    };
    final Object? j;
    try {
      j = await _request(
        'GET',
        Uri(
          path: '/api/v1/alarms/names',
          queryParameters: q.isEmpty ? null : q,
        ).toString(),
      );
    } on ApiException catch (e) {
      // Servers 0.19 and 0.20 read "names" as an alarm id.
      if (e.statusCode == 400 && e.message == 'invalid alarm id') {
        throw NotOnServer(404, e.message);
      }
      rethrow;
    }
    if (j is! Map) return const [];
    return [
      for (final n in (j['names'] as List? ?? const []))
        AlarmName.fromJson((n as Map).cast<String, dynamic>()),
    ];
  }

  @override
  Future<Alarm> acknowledge(int alarmId) async => Alarm.fromJson(
    await _request('POST', '/api/v1/alarms/$alarmId/ack')
        as Map<String, dynamic>,
  );

  @override
  Future<DateTime?> recordNow(int cameraId, int minutes) async {
    final j = await _request(
      'POST',
      '/api/v1/cameras/$cameraId/record',
      body: {'minutes': minutes},
    ) as Map<String, dynamic>;
    return DateTime.tryParse(j['until'] as String? ?? '')?.toLocal();
  }

  @override
  Future<void> stopRecordNow(int cameraId) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/record',
    body: {'stop': true},
  );

  @override
  Future<Map<int, DateTime>> manualRecordings() async {
    final j = await _request(
      'GET',
      '/api/v1/recording/manual',
    ) as Map<String, dynamic>;
    return {
      for (final e in ((j['cameras'] as Map?) ?? const {}).entries)
        if (int.tryParse('${e.key}') != null &&
            DateTime.tryParse('${e.value}') != null)
          int.parse('${e.key}'): DateTime.parse('${e.value}').toLocal(),
    };
  }

  @override
  Future<MyEventPrefs> myEventPrefs() async => MyEventPrefs.fromJson(
    await _request('GET', '/api/v1/me/event-prefs') as Map<String, dynamic>,
  );

  @override
  Future<MyEventPrefs> saveMyEventPrefs(EventPrefs prefs) async {
    await _request('PUT', '/api/v1/me/event-prefs', body: prefs.toJson());
    return myEventPrefs();
  }

  @override
  Future<MyEventPrefs> resetMyEventPrefs() async => MyEventPrefs.fromJson(
    await _request('DELETE', '/api/v1/me/event-prefs') as Map<String, dynamic>,
  );

  @override
  Future<Map<String, RoleEventDefault>> eventDefaults() async =>
      parseEventDefaults(
        await _request('GET', '/api/v1/event-prefs/defaults')
            as Map<String, dynamic>,
      );

  @override
  Future<Map<String, RoleEventDefault>> saveEventDefaults(
    Map<String, EventPrefs> roles, {
    bool resetUsers = false,
  }) async => parseEventDefaults(
    await _request(
      'PUT',
      '/api/v1/event-prefs/defaults',
      body: {
        'roles': {for (final e in roles.entries) e.key: e.value.toJson()},
        'reset_users': resetUsers,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<Alarm> raiseAlarm(int cameraId, {String note = ''}) async =>
      Alarm.fromJson(
        await _request(
          'POST',
          '/api/v1/cameras/$cameraId/alarm',
          body: {if (note.trim().isNotEmpty) 'note': note.trim()},
        ) as Map<String, dynamic>,
      );

  @override
  Future<Alarm> alarm(int id) async => Alarm.fromJson(
    await _request('GET', '/api/v1/alarms/$id') as Map<String, dynamic>,
  );

  @override
  Future<Alarm> claimAlarm(int id, {bool release = false}) async =>
      Alarm.fromJson(
        await _request(
          'POST',
          '/api/v1/alarms/$id/claim',
          body: {'release': release},
        ) as Map<String, dynamic>,
      );

  @override
  Future<AlarmNote> addAlarmNote(int id, String text) async =>
      AlarmNote.fromJson(
        await _request('POST', '/api/v1/alarms/$id/notes', body: {'text': text})
            as Map<String, dynamic>,
      );

  @override
  Future<Alarm> acknowledgeWithNote(int id, String note) async =>
      Alarm.fromJson(
        await _request('POST', '/api/v1/alarms/$id/ack', body: {'note': note})
            as Map<String, dynamic>,
      );

  @override
  Future<Alarm> resolveAlarm(
    int id, {
    String disposition = '',
    String note = '',
  }) async => Alarm.fromJson(
    await _request(
      'POST',
      '/api/v1/alarms/$id/resolve',
      body: {
        if (disposition.isNotEmpty) 'disposition': disposition,
        if (note.trim().isNotEmpty) 'note': note.trim(),
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<Alarm> snoozeAlarm(int id, int minutes, {String note = ''}) async =>
      Alarm.fromJson(
        await _request(
          'POST',
          '/api/v1/alarms/$id/snooze',
          body: {
            'minutes': minutes,
            if (note.trim().isNotEmpty) 'note': note.trim(),
          },
        ) as Map<String, dynamic>,
      );

  @override
  Future<Alarm> forwardAlarm(int id, String to, {String note = ''}) async =>
      Alarm.fromJson(
        await _request(
          'POST',
          '/api/v1/alarms/$id/forward',
          body: {'to': to, if (note.trim().isNotEmpty) 'note': note.trim()},
        ) as Map<String, dynamic>,
      );

  @override
  Future<List<ForwardTarget>> forwardTargets(int id) async {
    final j = await _request('GET', '/api/v1/alarms/$id/forward');
    return [
      if (j is Map && j['users'] is List)
        for (final u in j['users'] as List)
          if (u is Map) ForwardTarget.fromJson(u.cast<String, dynamic>()),
    ].where((t) => t.username.isNotEmpty).toList();
  }

  /// The most alarms the server acknowledges in one request.
  static const ackBatch = 200;

  /// Set once the server turns out to be older than 0.19, which has no
  /// bulk acknowledgement: alarms are then acknowledged one at a time.
  bool _ackOneByOne = false;

  @override
  Future<AckResult> acknowledgeAlarms(List<int> ids, {String note = ''}) async {
    final acknowledged = <int>[], skipped = <int>[];
    final unique = ids.toSet().toList();
    final text = note.trim();
    var i = 0;
    for (; i < unique.length && !_ackOneByOne; i += ackBatch) {
      final Object? j;
      try {
        j = await _request(
          'POST',
          '/api/v1/alarms/ack',
          body: {
            'ids': unique.sublist(i, min(i + ackBatch, unique.length)),
            if (text.isNotEmpty) 'note': text,
          },
        );
      } catch (e) {
        if (i > 0 || !olderServer(e)) rethrow;
        _ackOneByOne = true;
        break;
      }
      final r = AckResult.fromJson(j as Map<String, dynamic>);
      acknowledged.addAll(r.acknowledged);
      skipped.addAll(r.skipped);
    }
    for (final id in unique.skip(i)) {
      try {
        if (text.isEmpty) {
          await acknowledge(id);
        } else {
          await acknowledgeWithNote(id, text);
        }
        acknowledged.add(id);
      } on ApiException catch (e) {
        // Already acknowledged, gone, or not this user's to see.
        if (const {403, 404, 409}.contains(e.statusCode)) {
          skipped.add(id);
        } else {
          rethrow;
        }
      }
    }
    return AckResult(acknowledged: acknowledged, skipped: skipped);
  }

  @override
  Future<AlarmSettings> alarmSettings({int alarmId = 0}) async =>
      AlarmSettings.fromJson(
        await _request('GET', '/api/v1/alarm-settings') as Map<String, dynamic>,
      );

  @override
  Future<AlarmSettings> saveAlarmSettings(AlarmSettings settings) async =>
      AlarmSettings.fromJson(
        await _request('PUT', '/api/v1/alarm-settings', body: settings.toJson())
            as Map<String, dynamic>,
      );

  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async {
    final q = {
      if (query.isNotEmpty) 'q': query,
      if (like != null) 'like': '$like',
      if (cameraId != null) 'camera': '$cameraId',
      if (after != null) 'after': after.toUtc().toIso8601String(),
      'limit': '$limit',
    };
    final j = await _request(
      'GET',
      Uri(path: '/api/v1/objects', queryParameters: q).toString(),
    ) as Map<String, dynamic>;
    return ObjectResults(
      objects: [
        for (final o in (j['objects'] as List? ?? const []))
          SeenObject.fromJson(o as Map<String, dynamic>),
      ],
      understood: j['understood'] as String? ?? '',
      ignored: [for (final w in (j['ignored'] as List? ?? const [])) '$w'],
      freeText: j['free_text'] as bool? ?? false,
      ranked: j['ranked'] as bool? ?? false,
    );
  }

  @override
  Future<Uint8List> objectPicture(int id) =>
      _bytes('/api/v1/objects/$id/picture');

  @override
  Future<Uint8List> alarmPicture(int id) =>
      _bytes('/api/v1/alarms/$id/picture');

  @override
  Future<TrainingSet> trainingPictures() async {
    final j =
        await _request('GET', '/api/v1/ai/training') as Map<String, dynamic>;
    return TrainingSet(
      pictures: [
        for (final p in (j['pictures'] as List? ?? const []))
          TrainingPicture.fromJson(p as Map<String, dynamic>),
      ],
      classes: {
        for (final e in (j['classes'] as Map? ?? const {}).entries)
          '${e.key}': (e.value as num).toInt(),
      },
    );
  }

  @override
  Future<TrainingPicture> takeTrainingPicture(int cameraId) async =>
      TrainingPicture.fromJson(
        await _request(
          'POST',
          '/api/v1/ai/training',
          body: {'camera_id': cameraId},
        ) as Map<String, dynamic>,
      );

  @override
  Future<Uint8List> trainingPicture(int id) =>
      _bytes('/api/v1/ai/training/$id/picture');

  @override
  Future<TrainingPicture> setTrainingBoxes(
    int id,
    List<TrainingBox> boxes,
  ) async => TrainingPicture.fromJson(
    await _request(
      'PUT',
      '/api/v1/ai/training/$id',
      body: {
        'boxes': [for (final b in boxes) b.toJson()],
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteTrainingPicture(int id) =>
      _request('DELETE', '/api/v1/ai/training/$id');

  @override
  Future<Uint8List> trainingKit() => _bytes('/api/v1/ai/training/kit');

  @override
  Future<SiteDetector> siteDetector() async => SiteDetector.fromJson(
    await _request('GET', '/api/v1/ai/detector') as Map<String, dynamic>,
  );

  @override
  Future<SiteDetector> installSiteDetector(List<int> zipped) async {
    final res = await _raw('PUT', '/api/v1/ai/detector', body: zipped);
    final text = utf8.decode(await _body(res));
    final j = text.isEmpty ? null : jsonDecode(text);
    if (res.statusCode != HttpStatus.ok) {
      throw ApiException(
        res.statusCode,
        j is Map && j['error'] is String
            ? j['error'] as String
            : 'The server answered ${res.statusCode}.',
      );
    }
    return SiteDetector.fromJson(j as Map<String, dynamic>);
  }

  @override
  Future<void> removeSiteDetector() =>
      _request('DELETE', '/api/v1/ai/detector');

  @override
  Future<List<TaughtClass>> classes() async {
    final j =
        await _request('GET', '/api/v1/ai/classes') as Map<String, dynamic>;
    return [
      for (final c in (j['classes'] as List? ?? const []))
        TaughtClass.fromJson(c as Map<String, dynamic>),
    ];
  }

  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) async => TaughtClass.fromJson(
    await _request(
      'POST',
      '/api/v1/ai/classes',
      body: {
        'name': name,
        'kind': kind,
        'positives': positives,
        'negatives': negatives,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteClass(int id) =>
      _request('DELETE', '/api/v1/ai/classes/$id');

  @override
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  }) async {
    final q = {
      if (cameraId != null) 'camera': '$cameraId',
      if (after != null) 'after': after.toUtc().toIso8601String(),
      if (before != null) 'before': before.toUtc().toIso8601String(),
      if (query.isNotEmpty) 'q': query,
      'limit': '$limit',
    };
    final j = await _request(
      'GET',
      Uri(path: '/api/v1/bookmarks', queryParameters: q).toString(),
    );
    return [
      for (final b in (j['bookmarks'] as List? ?? const []))
        Bookmark.fromJson(b as Map<String, dynamic>),
    ];
  }

  @override
  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  }) async => Bookmark.fromJson(
    await _request(
      'POST',
      '/api/v1/bookmarks',
      body: {
        'camera_id': cameraId,
        'start': start.toUtc().toIso8601String(),
        if (end != null) 'end': end.toUtc().toIso8601String(),
        'note': note,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => _request(
    'DELETE',
    '/api/v1/bookmarks/$id',
    headers: _confirmHeaders(confirmPassword, confirmCode),
  );

  @override
  Future<List<Incident>> incidents({
    String status = '',
    String query = '',
    int limit = 200,
  }) async {
    final q = {
      if (status.isNotEmpty) 'status': status,
      if (query.trim().isNotEmpty) 'q': query.trim(),
      'limit': '$limit',
    };
    final j = await _request(
      'GET',
      Uri(path: '/api/v1/incidents', queryParameters: q).toString(),
    );
    return [
      for (final i in (j is Map ? j['incidents'] : null) as List? ?? const [])
        if (i is Map) Incident.fromJson(i.cast<String, dynamic>()),
    ];
  }

  @override
  Future<Incident> incident(int id) async => Incident.fromJson(
    await _request('GET', '/api/v1/incidents/$id') as Map<String, dynamic>,
  );

  @override
  Future<Incident> createIncident({
    required String title,
    int priority = 0,
    String summary = '',
    List<int> alarmIds = const [],
  }) async => Incident.fromJson(
    await _request(
      'POST',
      '/api/v1/incidents',
      body: {
        'title': title.trim(),
        if (priority > 0) 'priority': priority,
        if (summary.trim().isNotEmpty) 'summary': summary.trim(),
        if (alarmIds.isNotEmpty) 'alarm_ids': alarmIds,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<Incident> updateIncident(
    int id, {
    String? title,
    int? priority,
    String? summary,
    String? owner,
    String? status,
    String? outcome,
  }) async => Incident.fromJson(
    await _request(
      'PATCH',
      '/api/v1/incidents/$id',
      body: {
        'title': ?title?.trim(),
        'priority': ?priority,
        'summary': ?summary?.trim(),
        'owner': ?owner?.trim(),
        'status': ?status,
        'outcome': ?outcome?.trim(),
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<IncidentItem> addIncidentItem(int id, NewIncidentItem item) async =>
      IncidentItem.fromJson(
        await _request(
          'POST',
          '/api/v1/incidents/$id/items',
          body: item.toJson(),
        ) as Map<String, dynamic>,
      );

  @override
  Future<void> removeIncidentItem(
    int id,
    int itemId, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => _request(
    'DELETE',
    '/api/v1/incidents/$id/items/$itemId',
    headers: _confirmHeaders(confirmPassword, confirmCode),
  );

  @override
  Future<void> deleteIncident(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => _request(
    'DELETE',
    '/api/v1/incidents/$id',
    headers: _confirmHeaders(confirmPassword, confirmCode),
  );

  @override
  Future<IncidentReport> incidentReport(int id) async {
    final res = await _raw('GET', '/api/v1/incidents/$id/report');
    final bytes = await _body(res);
    if (res.statusCode != HttpStatus.ok) {
      if (res.statusCode == HttpStatus.unauthorized) {
        _refused('/api/v1/incidents');
      }
      _fail(res.statusCode, bytes);
    }
    return (
      fileName: attachmentName(
        res.headers.value('content-disposition'),
        'incident-$id.html',
      ),
      html: bytes,
    );
  }

  /// Every site map, without layouts.
  @override
  Future<List<SiteMap>> maps() async {
    final j = await _request('GET', '/api/v1/maps');
    return [
      for (final m in (j['maps'] as List? ?? const []))
        SiteMap.fromJson(m as Map<String, dynamic>),
    ];
  }

  @override
  Future<SiteMap> map(int id) async => SiteMap.fromJson(
    await _request('GET', '/api/v1/maps/$id') as Map<String, dynamic>,
  );

  /// Adds an empty map (admins only).
  @override
  Future<SiteMap> createMap(String name) async => SiteMap.fromJson(
    await _request('POST', '/api/v1/maps', body: {'name': name})
        as Map<String, dynamic>,
  );

  /// Saves a map's name and layout (admins only).
  @override
  Future<SiteMap> saveMap(SiteMap m) async => SiteMap.fromJson(
    await _request(
      'PUT',
      '/api/v1/maps/${m.id}',
      body: {'name': m.name, 'layout': m.layoutJson()},
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> deleteMap(int id) => _request('DELETE', '/api/v1/maps/$id');

  /// The plan image of a map, PNG or JPEG.
  @override
  Future<Uint8List> mapImage(int id) async {
    final res = await _raw('GET', '/api/v1/maps/$id/image');
    final bytes = await _body(res);
    if (res.statusCode != HttpStatus.ok) {
      throw ApiException(res.statusCode, 'This map has no plan image.');
    }
    return bytes;
  }

  /// Reads a picture, or throws the server's error.
  Future<Uint8List> _bytes(String path) async {
    final res = await _raw('GET', path);
    final bytes = await _body(res);
    if (res.statusCode != HttpStatus.ok) _fail(res.statusCode, bytes);
    return bytes;
  }

  /// Throws the server's error from an answer read as bytes.
  Never _fail(int status, Uint8List body) {
    String msg = 'The server answered $status.';
    var json = false;
    try {
      final j = jsonDecode(utf8.decode(body));
      if (j is Map && j['error'] is String) {
        msg = j['error'] as String;
        json = true;
      }
    } catch (_) {}
    if (status == 404 && !json) throw NotOnServer(status, msg);
    throw ApiException(status, msg);
  }

  /// Downloads a CSV file, keeping the name the server gave it, or
  /// [fallback].
  Future<CsvFile> _csv(
    String path,
    Map<String, String> query,
    String fallback,
  ) async {
    final res = await _raw(
      'GET',
      Uri(path: path, queryParameters: query.isEmpty ? null : query).toString(),
    );
    final bytes = await _body(res);
    if (res.statusCode != HttpStatus.ok) {
      if (res.statusCode == HttpStatus.unauthorized) _refused(path);
      _fail(res.statusCode, bytes);
    }
    return (
      fileName: attachmentName(
        res.headers.value('content-disposition'),
        fallback,
      ),
      bytes: bytes,
      truncated: res.headers.value('x-truncated') == 'true',
    );
  }

  /// Uploads a new plan image (admins only); returns the updated map.
  @override
  Future<SiteMap> uploadMapImage(int id, List<int> image) async {
    final res = await _raw('PUT', '/api/v1/maps/$id/image', body: image);
    final text = utf8.decode(await _body(res));
    final j = text.isEmpty ? null : jsonDecode(text);
    if (res.statusCode != HttpStatus.ok) {
      throw ApiException(
        res.statusCode,
        j is Map && j['error'] is String
            ? j['error'] as String
            : 'The server answered ${res.statusCode}.',
      );
    }
    return SiteMap.fromJson(j as Map<String, dynamic>);
  }

  Future<HttpClientResponse> _raw(
    String method,
    String path, {
    List<int>? body,
  }) async {
    final req = await _http.openUrl(method, base.resolve(path));
    req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
    if (body != null) {
      req.headers.contentType = ContentType('application', 'octet-stream');
      req.contentLength = body.length;
      req.add(body);
    }
    return req.close().timeout(const Duration(seconds: 60));
  }

  /// Reads a whole body. With [idle], fails with a [TimeoutException]
  /// (which closes the connection) once nothing has come for that long, so
  /// an answer that stops part way doesn't hang its caller; a long one
  /// still arrives while it keeps coming.
  static Future<Uint8List> consolidateBytes(
    Stream<List<int>> s, {
    Duration? idle,
  }) async {
    final b = BytesBuilder(copy: false);
    await for (final c in idle == null ? s : s.timeout(idle)) {
      b.add(c);
    }
    return b.takeBytes();
  }

  /// Reads a whole answer from the server, giving up when it stalls.
  Future<Uint8List> _body(Stream<List<int>> s) =>
      consolidateBytes(s, idle: requestTimeout);

  /// Downloads a recorded clip of [cameraId] from [start] to [end] into
  /// [out] (operators and admins). Calls [onBytes] as data arrives, and
  /// [onTime] with how far into the clip the video has come, and returns
  /// the file's SHA-256, which the server also writes to its audit log.
  ///
  /// From 0.19 the server sends the clip's SHA-256 and length after it, as
  /// the trailers [exportSha256Trailer] and [exportBytesTrailer]. What
  /// arrived must match both, and a clip whose connection broke before
  /// them (the server breaks it when the recording can't be read to the
  /// end) throws [ExportIncomplete]. Older servers send neither.
  ///
  /// When [cancel] completes, the transfer stops, the connection closes
  /// (so the server stops reading the recording) and [ExportCancelled] is
  /// thrown.
  Future<String> exportClip(
    int cameraId,
    DateTime start,
    DateTime end,
    IOSink out, {
    void Function(int bytes)? onBytes,
    void Function(Duration received)? onTime,
    Future<void>? cancel,
    bool partial = false,
    void Function(ClipCoverage coverage)? onCoverage,
  }) async {
    final url = base.replace(
      path: '/api/v1/cameras/$cameraId/export',
      queryParameters: {
        'start': start.toUtc().toIso8601String(),
        'end': end.toUtc().toIso8601String(),
        if (partial) 'partial': '1',
      },
    );
    // Read straight off the connection: Dart's HttpClient can't read
    // trailers, and fails on an answer that has them.
    final finished = Completer<bool>();
    // A cancel can come before anything waits for the answer.
    unawaited(finished.future.then((_) {}, onError: (Object _) {}));
    Socket? socket;
    var cancelled = false;
    unawaited(
      cancel?.then((_) {
        cancelled = true;
        if (!finished.isCompleted) {
          finished.completeError(const ExportCancelled());
        }
        socket?.destroy();
      }),
    );
    final Socket s;
    try {
      s = socket = await _connect(url);
    } on HandshakeException {
      final fp = _lastRejected;
      if (fp == null) rethrow;
      throw UntrustedCertificate(fp, changed: pinnedFingerprint != null);
    }
    if (cancelled) {
      s.destroy();
      throw const ExportCancelled();
    }
    final digest = _DigestSink();
    final hash = sha256.startChunkedConversion(digest);
    final clock = onTime == null ? null : Mp4Clock();
    final refusal = BytesBuilder(copy: false);
    var ok = false;
    var n = 0;
    final reader = HttpResponseReader(
      onHead: (status, _) => ok = status == HttpStatus.ok,
      onBody: (chunk) {
        if (!ok) {
          // The error a refused export comes with; never a whole clip.
          if (refusal.length < 64 * 1024) refusal.add(chunk);
          return;
        }
        out.add(chunk);
        hash.add(chunk);
        n += chunk.length;
        onBytes?.call(n);
        if (clock != null) {
          final before = clock.received;
          clock.add(chunk);
          if (clock.received != before) onTime!(clock.received);
        }
      },
    );
    s.listen(
      (data) {
        if (finished.isCompleted) return;
        try {
          reader.add(data);
        } catch (e, st) {
          finished.completeError(e, st);
          s.destroy();
          return;
        }
        if (reader.done) {
          finished.complete(true);
          s.destroy();
        }
      },
      onError: (Object e, StackTrace st) {
        if (finished.isCompleted) return;
        // A connection that breaks once the clip has started is a clip
        // that did not arrive whole, whatever the network said about it.
        if (reader.headed && ok) {
          finished.complete(false);
        } else {
          finished.completeError(e, st);
        }
      },
      onDone: () {
        if (!finished.isCompleted) finished.complete(reader.close());
      },
      cancelOnError: true,
    );
    // A failed write breaks the connection, which the reading above sees.
    unawaited(s.done.then((_) {}, onError: (Object _) {}));
    final host = url.host.contains(':') ? '[${url.host}]' : url.host;
    s.add(
      latin1.encode(
        'GET ${url.path}?${url.query} HTTP/1.1\r\n'
        'Host: $host:${url.port}\r\n'
        'Authorization: Bearer $token\r\n'
        'Accept-Encoding: identity\r\n'
        'TE: trailers\r\n'
        'Connection: close\r\n'
        '\r\n',
      ),
    );
    final bool whole;
    try {
      whole = await finished.future;
    } finally {
      s.destroy();
    }
    final status = reader.status;
    if (status == null || !reader.headed) {
      throw const ExportIncomplete(
        'The connection to the server closed before it answered.',
      );
    }
    if (!ok) {
      Object? json;
      try {
        json = jsonDecode(utf8.decode(refusal.takeBytes()));
      } catch (_) {}
      final err =
          DiskUnavailable.fromJson(status, json) ?? apiError(status, json);
      if (status == HttpStatus.unauthorized) _refused(url.path);
      throw err;
    }
    hash.close();
    await out.flush();
    final sum = digest.value.toString();
    _checkClip(reader, whole: whole, sha256: sum, bytes: n);
    onCoverage?.call(ClipCoverage.fromTrailers(reader.trailers));
    return sum;
  }

  /// Checks a clip that arrived ([whole] when its answer came to its end)
  /// against the SHA-256 and length the server sent after it.
  static void _checkClip(
    HttpResponseReader r, {
    required bool whole,
    required String sha256,
    required int bytes,
  }) {
    if (!whole) {
      throw const ExportIncomplete(
        'The connection broke before the whole clip arrived.',
      );
    }
    final promised = {
      for (final t in (r.headers['trailer'] ?? '').split(','))
        t.trim().toLowerCase(),
    };
    if (!promised.contains(exportSha256Trailer.toLowerCase()) &&
        !promised.contains(exportBytesTrailer.toLowerCase())) {
      // A server before 0.19 sends neither.
      return;
    }
    final wantSum = r.trailers[exportSha256Trailer.toLowerCase()];
    final wantBytes = int.tryParse(
      r.trailers[exportBytesTrailer.toLowerCase()] ?? '',
    );
    if (wantSum == null || wantBytes == null) {
      throw const ExportIncomplete(
        'The server did not send the clip’s SHA-256 and length after it, '
        'so the clip can’t be checked.',
      );
    }
    if (wantBytes != bytes) {
      throw ExportIncomplete(
        '$bytes bytes of the clip arrived, but the server sent $wantBytes.',
      );
    }
    if (wantSum.trim().toLowerCase() != sha256) {
      throw const ExportIncomplete(
        'The clip that arrived does not match the SHA-256 the server sent '
        'with it.',
      );
    }
  }

  Future<Socket> _connect(Uri url) {
    const timeout = Duration(seconds: 10);
    if (url.scheme == 'https') {
      return SecureSocket.connect(
        url.host,
        url.port,
        context: tlsContext,
        onBadCertificate: trusts,
        timeout: timeout,
      );
    }
    return Socket.connect(url.host, url.port, timeout: timeout);
  }

  /// Asks the server to scan its network for ONVIF cameras (admins only).
  @override
  Future<List<DiscoveredDevice>> discover() async {
    final j = await _request('POST', '/api/v1/cameras/discover');
    return [
      for (final d in (j['devices'] as List? ?? const []))
        DiscoveredDevice.fromJson(d as Map<String, dynamic>),
    ];
  }

  /// Looks for cameras at each address in [range]: 192.168.1.0/24,
  /// 192.168.1.10-60 or one address. For cameras the network-wide
  /// search doesn't find, such as on another subnet.
  Future<List<DiscoveredDevice>> scanCameras(String range) async {
    final j = await _request(
      'POST',
      '/api/v1/cameras/scan',
      body: {'range': range},
    );
    return [
      for (final d in (j['devices'] as List? ?? const []))
        DiscoveredDevice.fromJson(d as Map<String, dynamic>),
    ];
  }

  /// Adds a camera; the server logs in to it over ONVIF and reads its
  /// streams, which can take up to 30 seconds (admins only).
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async => Camera.fromJson(
    await _request(
      'POST',
      '/api/v1/cameras',
      body: {
        'address': address,
        'username': username,
        'password': password,
        'name': name,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<DeviceDetails> deviceDetails(int cameraId) async =>
      DeviceDetails.fromJson(
        await _request('GET', '/api/v1/cameras/$cameraId/device')
            as Map<String, dynamic>,
      );

  @override
  Future<CameraNetworkReply> cameraNetwork(int cameraId) async =>
      CameraNetworkReply.fromJson(
        await _request('GET', '/api/v1/cameras/$cameraId/network')
            as Map<String, dynamic>,
      );

  @override
  Future<NetworkChange> setCameraNetwork(
    int cameraId,
    CameraNetworkSettings settings,
  ) async => NetworkChange.fromJson(
    await _request(
      'PUT',
      '/api/v1/cameras/$cameraId/network',
      body: settings.toJson(),
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> rebootCamera(int cameraId) =>
      _request('POST', '/api/v1/cameras/$cameraId/reboot');

  @override
  Future<void> setCameraPassword(int cameraId, String password) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/password',
    body: {'password': password},
  );

  @override
  Future<Camera> replaceCamera(
    int cameraId, {
    required String address,
    required String username,
    required String password,
  }) async => Camera.fromJson(
    await _request(
      'POST',
      '/api/v1/cameras/$cameraId/replace',
      body: {'address': address, 'username': username, 'password': password},
    ) as Map<String, dynamic>,
  );

  @override
  Future<List<int>> applyRecordingDefaults({
    List<int> cameras = const [],
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    final j = await _request(
      'POST',
      '/api/v1/cameras/recording-defaults',
      body: {'cameras': cameras},
      headers: _confirmHeaders(confirmPassword, confirmCode),
    );
    return [for (final id in (j['cameras'] as List? ?? const [])) id as int];
  }

  @override
  Future<List<RecordingTemplate>> recordingTemplates() async {
    final j = await _request('GET', '/api/v1/recording-templates');
    return [
      for (final t in (j['templates'] as List? ?? const []))
        RecordingTemplate.fromJson((t as Map).cast<String, dynamic>()),
    ];
  }

  @override
  Future<SavedTemplates> setRecordingTemplates(
    List<RecordingTemplate> templates, {
    Map<String, String> reassign = const {},
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    final j = await _request(
      'PUT',
      '/api/v1/recording-templates',
      body: {
        'templates': [for (final t in templates) t.toJson()],
        if (reassign.isNotEmpty) 'reassign': reassign,
      },
      headers: _confirmHeaders(confirmPassword, confirmCode),
    );
    return (
      templates: [
        for (final t in (j['templates'] as List? ?? const []))
          RecordingTemplate.fromJson((t as Map).cast<String, dynamic>()),
      ],
      moved: [
        for (final m in (j['moved'] as List? ?? const []))
          if (m is Map) TemplateMove.fromJson(m.cast<String, dynamic>()),
      ],
    );
  }

  @override
  Future<ClockOverview> clocks() async => ClockOverview.fromJson(
    await _request('GET', '/api/v1/clocks') as Map<String, dynamic>,
  );

  @override
  Future<ClockOverview> setTimeSync(TimeSyncSettings settings) async =>
      ClockOverview.fromJson(
        await _request('PUT', '/api/v1/clocks', body: settings.toJson())
            as Map<String, dynamic>,
      );

  @override
  Future<ClockOverview> syncClocks() async => ClockOverview.fromJson(
    await _request('POST', '/api/v1/clocks/sync') as Map<String, dynamic>,
  );

  @override
  Future<CameraClock> setCameraClockSync(int cameraId, bool sync) async =>
      CameraClock.fromJson(
        await _request(
          'PUT',
          '/api/v1/cameras/$cameraId/clock',
          body: {'sync': sync},
        ) as Map<String, dynamic>,
      );

  @override
  Future<CameraClock> syncCameraClock(int cameraId) async =>
      CameraClock.fromJson(
        await _request('POST', '/api/v1/cameras/$cameraId/clock/sync')
            as Map<String, dynamic>,
      );

  @override
  Future<List<EmailGroup>> emailGroups() async {
    final j = await _request('GET', '/api/v1/email-groups');
    return [
      for (final g in (j['groups'] as List? ?? const []))
        EmailGroup.fromJson((g as Map).cast<String, dynamic>()),
    ];
  }

  @override
  Future<List<EmailGroup>> setEmailGroups(List<EmailGroup> groups) async {
    final j = await _request(
      'PUT',
      '/api/v1/email-groups',
      body: {
        'groups': [for (final g in groups) g.toJson()],
      },
    );
    return [
      for (final g in (j['groups'] as List? ?? const []))
        EmailGroup.fromJson((g as Map).cast<String, dynamic>()),
    ];
  }

  @override
  Future<Uint8List> backup(
    String passphrase, {
    String password = '',
    String code = '',
  }) async {
    final req = await _http.openUrl('POST', base.resolve('/api/v1/backup'));
    req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
    req.headers.contentType = ContentType.json;
    req.write(
      jsonEncode({
        'passphrase': passphrase,
        if (password.isNotEmpty) 'password': password,
        if (code.trim().isNotEmpty) 'code': code.trim(),
      }),
    );
    final res = await req.close().timeout(const Duration(seconds: 120));
    final bytes = await _body(res);
    if (res.statusCode != HttpStatus.ok) {
      Object? j;
      try {
        j = jsonDecode(utf8.decode(bytes));
      } catch (_) {}
      if (res.statusCode == 401) _refused('/api/v1/backup');
      throw apiError(res.statusCode, j);
    }
    return bytes;
  }

  @override
  Future<({BackupManifest manifest, bool restarting})> restore(
    List<int> file,
    String passphrase, {
    bool restart = false,
    String password = '',
    String code = '',
  }) async {
    final req = await _http.openUrl(
      'POST',
      base.resolve('/api/v1/restore${restart ? '?restart=1' : ''}'),
    );
    req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
    // Base64, so any passphrase fits in a header.
    req.headers.set(
      'X-Backup-Passphrase',
      base64Url.encode(utf8.encode(passphrase)),
    );
    _confirmHeaders(password, code).forEach(req.headers.set);
    req.headers.contentType = ContentType('application', 'octet-stream');
    req.contentLength = file.length;
    req.add(file);
    final res = await req.close().timeout(const Duration(seconds: 120));
    final text = utf8.decode(await _body(res));
    Object? j;
    try {
      j = text.isEmpty ? null : jsonDecode(text);
    } on FormatException {
      if (res.statusCode == HttpStatus.ok) rethrow;
    }
    if (res.statusCode != HttpStatus.ok) {
      // A request for the password again comes as [PasswordRequired].
      throw apiError(res.statusCode, j);
    }
    final m = (j as Map).cast<String, dynamic>();
    return (
      manifest: BackupManifest.fromJson(
        (m['manifest'] as Map).cast<String, dynamic>(),
      ),
      restarting: m['restarting'] == true,
    );
  }

  /// A still picture from a camera, JPEG or PNG.
  Future<Uint8List> snapshot(int cameraId) =>
      _bytes('/api/v1/cameras/$cameraId/snapshot');

  /// Tells the server the user saved a picture of a camera's live video
  /// taken [at], for the audit log. Servers from 0.19.1 and before have
  /// no such record and answer 404 ([ApiException]).
  Future<void> notePicture(int cameraId, DateTime at) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/pictures',
    body: {'at': at.toUtc().toIso8601String()},
  );

  @override
  Future<DeviceList> devices() async {
    final j = await _request('GET', '/api/v1/devices');
    return DeviceList.fromJson(j is Map ? j.cast<String, dynamic>() : const {});
  }

  @override
  Future<Camera> initialiseCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async => Camera.fromJson(
    await _request(
      'POST',
      '/api/v1/devices/initialise',
      body: {
        'address': address,
        'username': username,
        'password': password,
        'name': name,
      },
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> removeCamera(int id, {String password = '', String code = ''}) =>
      deleteCamera(id, confirmPassword: password, confirmCode: code);

  /// Removes a camera. Its recordings are kept until the retention period
  /// ends. Servers after 0.19.0 may want the admin's password again, as
  /// [confirmPassword] and [confirmCode]: [PasswordRequired] says so.
  Future<void> deleteCamera(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => _request(
    'DELETE',
    '/api/v1/cameras/$id',
    headers: _confirmHeaders(confirmPassword, confirmCode),
  );

  /// Sets a camera's privacy zones (admins); the camera is asked to hide
  /// them itself.
  Future<Camera> setPrivacy(int cameraId, List<Zone> zones) async =>
      Camera.fromJson(
        await _request(
          'PUT',
          '/api/v1/cameras/$cameraId/privacy',
          body: {
            'zones': [for (final z in zones) z.toJson()],
          },
        ) as Map<String, dynamic>,
      );

  /// Renames a camera or moves it to another group (admins).
  Future<Camera> updateCamera(
    int id, {
    String? name,
    String? group,
    String? location,
    bool? recordingOff,

    /// True records only the main stream, false both.
    bool? mainStreamOnly,

    /// "" records all the time, "motion" or "detections" on events.
    String? recordMode,
    int? preEventSeconds,
    int? postEventSeconds,
    int? retentionDays,
    int? keepAllDays,

    /// When true, sets the recording schedule to [schedule] (null: always).
    bool setSchedule = false,
    RuleSchedule? schedule,

    /// When true, sets the server's analytics to [analytics] (null: off).
    bool setAnalytics = false,
    Analytics? analytics,

    /// A recording schedule by name; "" uses the camera's own.
    String? recordTemplate,

    /// Servers after 0.19.0 may want the admin's password again for a
    /// change that keeps less video: [PasswordRequired] says so.
    String confirmPassword = '',
    String confirmCode = '',
  }) async => Camera.fromJson(
    await _request(
      'PATCH',
      '/api/v1/cameras/$id',
      body: {
        'name': ?name,
        'group': ?group,
        'location': ?location,
        'recording_off': ?recordingOff,
        if (mainStreamOnly != null)
          'record_streams': mainStreamOnly ? 'hi' : '',
        'record_mode': ?recordMode,
        'pre_event_seconds': ?preEventSeconds,
        'post_event_seconds': ?postEventSeconds,
        'retention_days': ?retentionDays,
        'keep_all_days': ?keepAllDays,
        if (setSchedule) 'record_schedule': schedule?.toJson(),
        if (setAnalytics) 'analytics': analytics?.toJson(),
        'record_template': ?recordTemplate,
      },
      headers: _confirmHeaders(confirmPassword, confirmCode),
    ) as Map<String, dynamic>,
  );

  @override
  Future<PtzInfo> ptzInfo(int cameraId) async => PtzInfo.fromJson(
    await _request('GET', '/api/v1/cameras/$cameraId/ptz')
        as Map<String, dynamic>,
  );

  @override
  Future<PtzPointResult> ptzPoint(
    int cameraId, {
    required double x,
    required double y,
    double w = 0,
    double h = 0,
    bool out = false,
    double aspect = 0,
  }) async => PtzPointResult.fromJson(
    await _request(
      'POST',
      '/api/v1/cameras/$cameraId/ptz/point',
      body: {'x': x, 'y': y, 'w': w, 'h': h, 'out': out, 'aspect': aspect},
    ) as Map<String, dynamic>,
  );

  @override
  Future<void> ptzMove(
    int cameraId, {
    double pan = 0,
    double tilt = 0,
    double zoom = 0,
  }) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/ptz/move',
    body: {'pan': pan, 'tilt': tilt, 'zoom': zoom},
  );

  @override
  Future<List<ExportRecord>> verifyExport(String sha256) async {
    final j = await _request(
      'GET',
      '/api/v1/exports/verify?sha256=${Uri.encodeQueryComponent(sha256)}',
    ) as Map<String, dynamic>;
    return [
      for (final e in (j['matches'] as List? ?? const []))
        ExportRecord.fromJson((e as Map).cast<String, dynamic>()),
    ];
  }

  @override
  Future<CameraDeviceSettings> cameraSettings(int cameraId) async =>
      CameraDeviceSettings.fromJson(
        await _request('GET', '/api/v1/cameras/$cameraId/settings')
            as Map<String, dynamic>,
      );

  @override
  Future<void> setPicture(int cameraId, PictureSettings change) => _request(
    'PUT',
    '/api/v1/cameras/$cameraId/settings/picture',
    body: change.toJson(),
  );

  @override
  Future<void> setStream(
    int cameraId,
    String token, {
    int width = 0,
    int height = 0,
    int frameRate = 0,
    int bitrate = 0,
    int gop = 0,
    double? quality,
  }) => _request(
    'PUT',
    '/api/v1/cameras/$cameraId/settings/streams/${Uri.encodeComponent(token)}',
    body: {
      'quality': ?quality,
      if (width > 0) 'width': width,
      if (height > 0) 'height': height,
      if (frameRate > 0) 'frame_rate': frameRate,
      if (bitrate > 0) 'bitrate_kbps': bitrate,
      if (gop > 0) 'gop': gop,
    },
  );

  @override
  Future<void> cameraFocus(int cameraId, String action) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/settings/focus',
    body: {'action': action},
  );

  @override
  Future<void> setCameraRotation(int cameraId, String rotate, int degree) =>
      _request(
        'PUT',
        '/api/v1/cameras/$cameraId/settings/orientation',
        body: {'rotate': rotate, 'degree': degree},
      );

  @override
  Future<void> setCameraIrLamp(int cameraId, String state) => _request(
    'PUT',
    '/api/v1/cameras/$cameraId/settings/ir-lamp',
    body: {'state': state},
  );

  @override
  Future<Camera> setCameraTurn(int cameraId, int turn) async => Camera.fromJson(
    await _request(
      'PUT',
      '/api/v1/cameras/$cameraId/turn',
      body: {'turn': turn},
    ) as Map<String, dynamic>,
  );

  @override
  Future<TalkInfo> talkInfo(int cameraId) async => TalkInfo.fromJson(
    await _request('GET', '/api/v1/cameras/$cameraId/talk')
        as Map<String, dynamic>,
  );

  @override
  Future<TalkLink> openTalk(int cameraId, {int rate = talkSampleRate}) async {
    final url = base.replace(
      scheme: base.scheme == 'http' ? 'ws' : 'wss',
      path: '/api/v1/cameras/$cameraId/talk/live',
      queryParameters: {'rate': '$rate'},
    );
    final WebSocket ws;
    try {
      ws = await WebSocket.connect(
        url.toString(),
        headers: {HttpHeaders.authorizationHeader: 'Bearer $token'},
        customClient: _http,
      ).timeout(const Duration(seconds: 15));
    } on WebSocketException catch (e) {
      throw ApiException(
        502,
        'Cannot open the camera\'s speaker: ${e.message}',
      );
    }
    return WebSocketTalkLink.start(ws);
  }

  @override
  Future<List<Relay>> relays(int cameraId) async {
    final j = await _request(
      'GET',
      '/api/v1/cameras/$cameraId/relays',
    ) as Map<String, dynamic>;
    return [
      for (final r in (j['relays'] as List? ?? const []))
        Relay.fromJson((r as Map).cast<String, dynamic>()),
    ];
  }

  @override
  Future<void> setRelay(
    int cameraId,
    String token, {
    required bool active,
    int seconds = 0,
  }) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/relays/${Uri.encodeComponent(token)}',
    body: {'active': active, if (seconds > 0) 'seconds': seconds},
  );

  @override
  Future<void> ptzStop(int cameraId) =>
      _request('POST', '/api/v1/cameras/$cameraId/ptz/stop');

  @override
  Future<void> ptzPreset(int cameraId, String token) => _request(
    'POST',
    '/api/v1/cameras/$cameraId/ptz/preset',
    body: {'token': token},
  );

  @override
  Future<MediaInfo> mediaInfo() async {
    final m = MediaInfo.fromJson(await _request('GET', '/api/v1/media'));
    final t = tunnel;
    // Through a relay, the media ports are local ports of the tunnel.
    return t == null
        ? m
        : m.withPorts(
            webrtcPort: t.port('webrtc'),
            playbackPort: t.port('playback'),
          );
  }

  /// Sends a WebRTC offer to the media server's WHEP endpoint for [path]
  /// and returns its answer. The media server uses the same certificate as
  /// the API, so the pinned fingerprint protects this exchange too, and the
  /// SDP carries the DTLS fingerprints that protect the video itself.
  Future<WhepAnswer> whepOffer(int port, String path, String offerSdp) async {
    final url = base.replace(port: port, path: '/$path/whep');
    try {
      final req = await _http.postUrl(url);
      req.headers.set(HttpHeaders.authorizationHeader, _mediaAuth());
      req.headers.contentType = ContentType('application', 'sdp');
      req.write(offerSdp);
      final res = await req.close().timeout(const Duration(seconds: 15));
      final text = utf8.decode(await _body(res));
      if (res.statusCode != HttpStatus.created) {
        throw ApiException(res.statusCode, switch (res.statusCode) {
          // The media server turns a stream down the same way when the
          // server is too busy and when the sign-in has ended.
          401 =>
            'The server turned this stream down. It may be busy, or your '
                'sign-in may have ended.',
          403 => 'Not allowed to watch this camera.',
          404 => 'The camera stream is not available yet.',
          _ => 'The media server answered ${res.statusCode}.',
        });
      }
      final loc = res.headers.value(HttpHeaders.locationHeader);
      return WhepAnswer(text, loc == null ? null : url.resolve(loc));
    } on HandshakeException {
      final fp = _lastRejected;
      if (fp != null) {
        throw UntrustedCertificate(fp, changed: pinnedFingerprint != null);
      }
      rethrow;
    }
  }

  /// What [cameraId]'s timeline shows between [from] and [to] (at most 7
  /// days). Servers up to 0.19.1 answer with NotOnServer.
  @override
  Future<CameraActivity> activity(
    int cameraId,
    DateTime from,
    DateTime to,
  ) async {
    final j = await _request(
      'GET',
      Uri(
        path: '/api/v1/cameras/$cameraId/activity',
        queryParameters: {
          'from': from.toUtc().toIso8601String(),
          'to': to.toUtc().toIso8601String(),
        },
      ).toString(),
    );
    return CameraActivity.fromJson(j as Map<String, dynamic>);
  }

  /// Lists recorded spans of [path] between [from] and [to].
  Future<List<RecordingSpan>> recordings(
    int port,
    String path,
    DateTime from,
    DateTime to,
  ) async => (await recordingList(port, path, from, to)).spans;

  /// Lists recorded spans of [path] between [from] and [to], with the
  /// disks that may hold more of them but are not connected (servers from
  /// 0.21 say, in `Amax-Unavailable`), and how many recordings could not
  /// be read (`Amax-Skipped`).
  Future<RecordingList> recordingList(
    int port,
    String path,
    DateTime from,
    DateTime to,
  ) async {
    final url = base.replace(
      port: port,
      path: '/list',
      queryParameters: {
        'path': path,
        'start': from.toUtc().toIso8601String(),
        'end': to.toUtc().toIso8601String(),
      },
    );
    final res = await openPlayback(url);
    final text = utf8.decode(await _body(res));
    final unavailable = parseUnavailable(res.headers.value('amax-unavailable'));
    final skipped = int.tryParse(res.headers.value('amax-skipped') ?? '') ?? 0;
    if (res.statusCode == HttpStatus.notFound) {
      // Nothing recorded, or nothing that can be read now.
      return RecordingList(
        const [],
        unavailable: unavailable,
        skipped: skipped,
      );
    }
    if (res.statusCode != HttpStatus.ok) {
      throw ApiException(res.statusCode, switch (res.statusCode) {
        401 || 403 => 'Not allowed to watch recordings of this camera.',
        // The media server lists none of a day's recordings when it
        // cannot read one of them, such as one a full disk left empty.
        500 =>
          'The server could not read one of the recording files for this '
              'time, so it could not list any. It removes unreadable files '
              'within a few minutes: try again shortly.',
        _ => 'The recording server answered ${res.statusCode}.',
      });
    }
    return RecordingList(
      [
        for (final e in jsonDecode(text) as List)
          RecordingSpan.fromJson(e as Map<String, dynamic>),
      ]..sort((a, b) => a.start.compareTo(b.start)),
      unavailable: unavailable,
      skipped: skipped,
    );
  }

  /// The URL of a recorded clip on the media server, as fragmented MP4.
  Uri clipUrl(int port, String path, DateTime start, Duration length) =>
      base.replace(
        port: port,
        path: '/get',
        queryParameters: {
          'path': path,
          'start': start.toUtc().toIso8601String(),
          'duration': length.inSeconds.toString(),
          'format': 'fmp4',
        },
      );

  /// Opens a GET to the media server's playback service, with the user's
  /// credentials, over the pinned connection. The caller reads the body.
  Future<HttpClientResponse> openPlayback(Uri url) async {
    try {
      final req = await _http.getUrl(url);
      req.headers.set(HttpHeaders.authorizationHeader, _mediaAuth());
      return await req.close().timeout(const Duration(seconds: 30));
    } on HandshakeException {
      final fp = _lastRejected;
      if (fp != null) {
        throw UntrustedCertificate(fp, changed: pinnedFingerprint != null);
      }
      rethrow;
    }
  }

  /// Ends a WHEP session so the media server stops sending to it.
  Future<void> whepClose(Uri session) async {
    try {
      final req = await _http.deleteUrl(session);
      req.headers.set(HttpHeaders.authorizationHeader, _mediaAuth());
      final res = await req.close().timeout(const Duration(seconds: 5));
      await res.drain<void>();
    } catch (_) {
      // The server ends idle sessions itself.
    }
  }

  String _mediaAuth() =>
      'Basic ${base64Encode(utf8.encode('${username ?? ''}:${token ?? ''}'))}';

  void close() {
    _http.close(force: true);
    tunnel?.close();
    _ended.close();
  }
}

class _DigestSink implements Sink<Digest> {
  late Digest value;

  @override
  void add(Digest data) => value = data;

  @override
  void close() {}
}
