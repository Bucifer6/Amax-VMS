import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// How live video is played.
enum LiveEngine {
  /// The media player on Windows; WebRTC elsewhere, switching to the media
  /// player on desktops when WebRTC shows no picture.
  automatic('Automatic'),

  /// WebRTC only: lowest delay, and the only way through a relay.
  webrtc('WebRTC'),

  /// The media player (the one that plays recordings) over RTSPS.
  player('Media player');

  const LiveEngine(this.label);
  final String label;
}

/// The live video engine this device uses, kept between runs.
class LiveEngineChoice extends ValueNotifier<LiveEngine> {
  LiveEngineChoice._(super.value);

  static const _key = 'live.engine';

  /// The app's choice; [load] it before the first frame.
  static LiveEngineChoice instance = LiveEngineChoice._(LiveEngine.automatic);

  static Future<void> load() async {
    final p = await SharedPreferences.getInstance();
    instance.value = LiveEngine.values.firstWhere(
      (e) => e.name == p.getString(_key),
      orElse: () => LiveEngine.automatic,
    );
  }

  Future<void> set(LiveEngine engine) async {
    value = engine;
    final p = await SharedPreferences.getInstance();
    await p.setString(_key, engine.name);
  }

  /// Whether the media player can play live video here: desktops only,
  /// and not through a relay, which doesn't carry RTSPS ([rtspsPort] 0).
  static bool playerAvailable(int rtspsPort) =>
      rtspsPort > 0 &&
      (Platform.isWindows || Platform.isLinux || Platform.isMacOS);

  /// Whether to start with the media player rather than WebRTC.
  bool startWithPlayer(int rtspsPort) {
    if (!playerAvailable(rtspsPort)) return false;
    return switch (value) {
      LiveEngine.player => true,
      LiveEngine.webrtc => false,
      // WebRTC connects on Windows but draws no picture on some PCs.
      LiveEngine.automatic => Platform.isWindows,
    };
  }

  /// Whether to switch to the media player when WebRTC shows nothing.
  bool fallBackToPlayer(int rtspsPort) =>
      value == LiveEngine.automatic && playerAvailable(rtspsPort);
}
