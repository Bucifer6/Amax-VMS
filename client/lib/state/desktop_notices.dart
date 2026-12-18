import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:window_manager/window_manager.dart';

import '../ui/theme.dart';

/// Whether this device shows desktop notifications: Windows, macOS and
/// Linux.
bool get desktopNoticesSupported =>
    !kIsWeb && (Platform.isWindows || Platform.isMacOS || Platform.isLinux);

/// Whether one of the app's own extra windows (a view or page opened in a
/// new window) has the focus, as they last said. Set in the main window
/// (see monitors.dart).
bool extraWindowFocused = false;

/// Whether the app's main window is minimised or behind other windows, as
/// the platform last said ([state], or the app's own). Hidden (minimised)
/// and inactive (the window lost the focus to another program) count,
/// unless the focus went to one of the app's own extra windows, such as
/// Alarms on another monitor: the user is still working in the app.
/// Paused counts. Unknown counts as in front.
bool appInBackground([AppLifecycleState? state]) => switch (state ??
    WidgetsBinding.instance.lifecycleState) {
  AppLifecycleState.paused || AppLifecycleState.detached => true,
  AppLifecycleState.hidden || AppLifecycleState.inactive => !extraWindowFocused,
  AppLifecycleState.resumed || null => false,
};

/// One desktop notification: the event, the camera (or other source) and
/// the time, with an "Open" action. [payload] comes back to
/// [DesktopNotices.onOpen] when the user clicks it or Open.
@immutable
class DesktopNotice {
  const DesktopNotice({
    required this.title,
    required this.body,
    required this.payload,
  });

  final String title, body, payload;

  @override
  bool operator ==(Object other) =>
      other is DesktopNotice &&
      other.title == title &&
      other.body == body &&
      other.payload == payload;

  @override
  int get hashCode => Object.hash(title, body, payload);

  @override
  String toString() => 'DesktopNotice($title, $body, $payload)';
}

/// Sends desktop notifications. Replaced in tests.
abstract class DesktopNotices {
  /// Shows [notice]. Never throws: a device that can't show it shows
  /// nothing.
  Future<void> show(DesktopNotice notice);

  /// Takes away every notice the app has shown, from the screen and the
  /// system's list of notifications, as when the user signs out: they name
  /// cameras and events, for nobody else at this computer to read. Never
  /// throws.
  Future<void> clear();

  /// Called with a notice's payload when the user clicks it or its Open
  /// action, after the app's window has come to the front.
  void Function(String payload)? onOpen;
}

/// Desktop notifications through flutter_local_notifications.
class LocalDesktopNotices implements DesktopNotices {
  final _plugin = FlutterLocalNotificationsPlugin();
  Future<bool>? _ready;
  int _next = 0;

  @override
  void Function(String payload)? onOpen;

  static const _open = 'open';

  Future<bool> _start() async {
    try {
      final ok = await _plugin.initialize(
        settings: InitializationSettings(
          linux: const LinuxInitializationSettings(defaultActionName: 'Open'),
          macOS: DarwinInitializationSettings(
            requestSoundPermission: false,
            requestBadgePermission: false,
            notificationCategories: [
              DarwinNotificationCategory(
                'event',
                actions: [
                  DarwinNotificationAction.plain(
                    _open,
                    'Open',
                    options: {DarwinNotificationActionOption.foreground},
                  ),
                ],
              ),
            ],
          ),
          windows: const WindowsInitializationSettings(
            appName: AppBrand.name,
            appUserModelId: 'Amax.AmaxVMS.Client',
            guid: '5b3f2a8e-4c1d-4e7a-9f2b-6d8c0a1e3b57',
          ),
        ),
        onDidReceiveNotificationResponse: opened,
      );
      return ok ?? false;
    } catch (_) {
      // Built without the plugin, or the desktop has no notification
      // service.
      return false;
    }
  }

  /// The user clicked a notice or its Open. Every platform gives back the
  /// notice's payload: Linux and macOS the stored one; Windows the
  /// arguments of what was clicked, which [details] makes the payload for
  /// Open too. Anything else (as from an older build) opens Alarms.
  @visibleForTesting
  Future<void> opened(NotificationResponse r) async {
    final payload = r.payload;
    if (payload == null) return;
    try {
      await windowManager.show();
      if (await windowManager.isMinimized()) await windowManager.restore();
      await windowManager.focus();
    } catch (_) {
      // The window can't be raised here; the page still opens.
    }
    onOpen?.call(payload);
  }

  @override
  Future<void> show(DesktopNotice notice) async {
    if (!desktopNoticesSupported) return;
    if (!await (_ready ??= _start())) return;
    try {
      await _plugin.show(
        id: _next = (_next + 1) % 1000,
        title: notice.title,
        body: notice.body,
        payload: notice.payload,
        notificationDetails: details(notice),
      );
    } catch (_) {
      // Shown on screen anyway; the desktop notice is extra.
    }
  }

  @override
  Future<void> clear() async {
    if (!desktopNoticesSupported) return;
    if (!await (_ready ??= _start())) return;
    try {
      await _plugin.cancelAll();
    } catch (_) {
      // Nothing to take away, or the desktop can't.
    }
  }

  /// How [notice] shows on each desktop. Silent: the app plays its own
  /// alert sound when the user chose to hear one (App settings >
  /// Notifications). On Windows a button sends back its own arguments, not
  /// the notice's payload, so Open carries the payload.
  @visibleForTesting
  static NotificationDetails details(DesktopNotice notice) =>
      NotificationDetails(
        linux: const LinuxNotificationDetails(
          suppressSound: true,
          actions: [LinuxNotificationAction(key: _open, label: 'Open')],
        ),
        macOS: const DarwinNotificationDetails(
          categoryIdentifier: 'event',
          presentSound: false,
        ),
        windows: WindowsNotificationDetails(
          audio: WindowsNotificationAudio.silent(),
          actions: [WindowsAction(content: 'Open', arguments: notice.payload)],
        ),
      );
}

/// The app's desktop notifications.
DesktopNotices desktopNotices = LocalDesktopNotices();
