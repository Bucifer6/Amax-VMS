import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Which page the app opens on after sign-in.
enum StartPage {
  live('Live'),
  last('The page I was on');

  const StartPage(this.label);
  final String label;
}

/// "Most live video at once": the most live video the app plays together.
/// Over the limit, live tiles play their camera's small stream.
enum LiveCap {
  /// No limit: each tile plays the stream that suits its size (as before).
  automatic('Automatic', 0),

  /// Every tile plays its small stream, even a single or enlarged one.
  small('Small streams only', 0),
  mbit4('Up to 4 Mbit/s', 4),
  mbit8('Up to 8 Mbit/s', 8),
  mbit20('Up to 20 Mbit/s', 20);

  const LiveCap(this.label, this.mbit);
  final String label;

  /// The limit in megabits a second; 0 for [automatic] and [small].
  final double mbit;
}

/// The app's own settings on this device (App settings), as opposed to
/// the server's: kept in this device's settings file and never sent to a
/// server. Each setter saves at once.
class AppPrefs extends ChangeNotifier {
  /// The least and most seconds a camera tour shows each camera.
  static const leastTourSeconds = 3, mostTourSeconds = 600;

  /// What a new camera tour starts with, unless the user chose otherwise.
  static const standardTourSeconds = 10;

  static const _startKey = 'app.start_page';
  static const _lastKey = 'app.last_page';
  static const _rememberKey = 'app.remember_window';
  static const _fullKey = 'app.start_full_screen';
  static const _tourKey = 'app.tour_seconds';
  static const _noticesKey = 'app.desktop_notices';
  static const _soundKey = 'app.alert_sound';
  static const _remindKey = 'app.alarm_reminders';
  static const _capKey = 'app.live_cap';
  static const _serversKey = 'app.new_server_notices';

  StartPage _start = StartPage.live;
  String _last = '';
  bool _remember = false;
  bool _full = false;
  int _tour = standardTourSeconds;
  bool _notices = true;
  bool _sound = true;
  bool _remind = true;
  LiveCap _cap = LiveCap.automatic;
  bool _servers = true;

  /// The page the app opens on.
  StartPage get startPage => _start;

  /// The name of the page shown last, for [StartPage.last].
  String get lastPage => _last;

  /// Whether the main window opens where it was, at the size it was.
  bool get rememberWindow => _remember;

  /// Whether the main window opens full screen.
  bool get startFullScreen => _full;

  /// How long a new camera tour shows each camera, in seconds.
  int get tourSeconds => _tour;

  /// Whether events set to Sound or Pop up show as desktop notifications
  /// while the app is minimised or behind other windows.
  bool get desktopNotices => _notices;

  /// Whether events set to Sound or Pop up, and rules, play the alert
  /// sound.
  bool get alertSound => _sound;

  /// Whether alarms nobody has acknowledged are announced again each
  /// time they escalate ("not acknowledged after 40 min"): the sound,
  /// the message, the tile and the rule's pop-up window. On to start
  /// with. Off, they still wait on the Alarms page.
  bool get alarmReminders => _remind;

  /// The most live video the app plays at once.
  LiveCap get liveCap => _cap;

  /// Whether the app tells the user about servers it finds on this
  /// network that aren't in its list (on to start with): see
  /// `ServerScout`.
  bool get newServerNotices => _servers;

  Future<void> load() async {
    final p = await SharedPreferences.getInstance();
    _start = StartPage.values.firstWhere(
      (s) => s.name == p.getString(_startKey),
      orElse: () => StartPage.live,
    );
    _last = p.getString(_lastKey) ?? '';
    _remember = p.getBool(_rememberKey) ?? false;
    _full = p.getBool(_fullKey) ?? false;
    _tour = clampTour(p.getInt(_tourKey) ?? standardTourSeconds);
    _notices = p.getBool(_noticesKey) ?? true;
    _sound = p.getBool(_soundKey) ?? true;
    _remind = p.getBool(_remindKey) ?? true;
    _cap = LiveCap.values.firstWhere(
      (c) => c.name == p.getString(_capKey),
      orElse: () => LiveCap.automatic,
    );
    _servers = p.getBool(_serversKey) ?? true;
    notifyListeners();
  }

  /// [seconds] kept between [leastTourSeconds] and [mostTourSeconds].
  static int clampTour(int seconds) =>
      seconds.clamp(leastTourSeconds, mostTourSeconds);

  Future<void> setStartPage(StartPage v) async {
    _start = v;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setString(_startKey, v.name);
  }

  /// Notes the page shown now, for [StartPage.last]. Saved quietly: no
  /// one needs to hear about it.
  Future<void> noteLastPage(String page) async {
    if (page == _last) return;
    _last = page;
    await (await SharedPreferences.getInstance()).setString(_lastKey, page);
  }

  Future<void> setRememberWindow(bool on) async {
    _remember = on;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setBool(_rememberKey, on);
  }

  Future<void> setStartFullScreen(bool on) async {
    _full = on;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setBool(_fullKey, on);
  }

  Future<void> setTourSeconds(int seconds) async {
    _tour = clampTour(seconds);
    notifyListeners();
    await (await SharedPreferences.getInstance()).setInt(_tourKey, _tour);
  }

  Future<void> setDesktopNotices(bool on) async {
    _notices = on;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setBool(_noticesKey, on);
  }

  Future<void> setAlertSound(bool on) async {
    _sound = on;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setBool(_soundKey, on);
  }

  Future<void> setAlarmReminders(bool on) async {
    _remind = on;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setBool(_remindKey, on);
  }

  Future<void> setNewServerNotices(bool on) async {
    _servers = on;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setBool(_serversKey, on);
  }

  Future<void> setLiveCap(LiveCap cap) async {
    _cap = cap;
    notifyListeners();
    await (await SharedPreferences.getInstance()).setString(_capKey, cap.name);
  }
}

/// The app's one set of App settings.
final appPrefs = AppPrefs();
