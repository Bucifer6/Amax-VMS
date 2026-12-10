import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../state/board.dart';

const _accent = Color(0xFF1F5FAD);

/// Colours that carry a meaning, so every screen uses the same ones.
/// Each is always shown with a word or icon too, never alone.
class StateColors extends ThemeExtension<StateColors> {
  const StateColors({
    required this.alarm,
    required this.motion,
    required this.offline,
    required this.normal,
    required this.recording,
  });

  final Color alarm, motion, offline, normal, recording;

  static const light = StateColors(
    alarm: Color(0xFFC62828),
    motion: Color(0xFF1565C0),
    offline: Color(0xFF6B7178),
    normal: Color(0xFF2E7D32),
    recording: Color(0xFFC62828),
  );

  // Lighter, softer versions for dark backgrounds.
  static const dark = StateColors(
    alarm: Color(0xFFEF7A7A),
    motion: Color(0xFF7DB3F0),
    offline: Color(0xFF9AA0A6),
    normal: Color(0xFF81C784),
    recording: Color(0xFFEF7A7A),
  );

  Color of(Attention a) => switch (a) {
    Attention.alarm => alarm,
    Attention.motion => motion,
    Attention.offline => offline,
    Attention.normal => normal,
    Attention.unknown => offline,
  };

  static StateColors read(BuildContext context) =>
      Theme.of(context).extension<StateColors>() ?? light;

  @override
  StateColors copyWith({
    Color? alarm,
    Color? motion,
    Color? offline,
    Color? normal,
    Color? recording,
  }) => StateColors(
    alarm: alarm ?? this.alarm,
    motion: motion ?? this.motion,
    offline: offline ?? this.offline,
    normal: normal ?? this.normal,
    recording: recording ?? this.recording,
  );

  @override
  StateColors lerp(StateColors? other, double t) => other == null
      ? this
      : StateColors(
          alarm: Color.lerp(alarm, other.alarm, t)!,
          motion: Color.lerp(motion, other.motion, t)!,
          offline: Color.lerp(offline, other.offline, t)!,
          normal: Color.lerp(normal, other.normal, t)!,
          recording: Color.lerp(recording, other.recording, t)!,
        );
}

/// Words and icons for each state, shown beside the colour.
String attentionLabel(Attention a) => switch (a) {
  Attention.alarm => 'Alarm',
  Attention.motion => 'Motion',
  Attention.offline => 'Offline',
  Attention.normal => 'Online',
  Attention.unknown => 'Status unknown',
};

IconData attentionIcon(Attention a) => switch (a) {
  Attention.alarm => Icons.notification_important,
  Attention.motion => Icons.directions_run,
  Attention.offline => Icons.videocam_off,
  Attention.normal => Icons.videocam,
  Attention.unknown => Icons.help_outline,
};

/// White or near-black, whichever reads better on [fill].
Color readableOn(Color fill) {
  const dark = Color(0xFF14171A);
  double contrast(Color a, Color b) {
    final la = a.computeLuminance(), lb = b.computeLuminance();
    return (math.max(la, lb) + 0.05) / (math.min(la, lb) + 0.05);
  }

  return contrast(Colors.white, fill) >= contrast(dark, fill)
      ? Colors.white
      : dark;
}

String alarmKindLabel(String kind) => switch (kind) {
  'motion' => 'Motion',
  'person' => 'Person',
  'vehicle' => 'Vehicle',
  'object' => 'Detection',
  'tamper' => 'Tampering',
  'input' => 'Input',
  'door_forced' => 'Door forced',
  'door_held' => 'Door held open',
  'access_denied' => 'Access denied',
  'rule' => 'Raised by a rule',
  _ => pointKinds[kind]?.$1 ?? (kind.isEmpty ? 'Alarm' : kind),
};

/// Amber for faults (a detector or link that is not working), dark enough
/// to read on light backgrounds and light enough on dark ones.
Color faultColor(BuildContext context) =>
    Theme.of(context).brightness == Brightness.dark
    ? const Color(0xFFFFB74D)
    : const Color(0xFF9A5B00);

/// What a point from a panel or other system can be: its label and icon.
const pointKinds = <String, (String, IconData)>{
  'fire': ('Fire', Icons.local_fire_department),
  'smoke': ('Smoke detector', Icons.sensors),
  'heat': ('Heat detector', Icons.thermostat),
  'call_point': ('Call point', Icons.crisis_alert),
  'sprinkler': ('Sprinkler', Icons.water_drop),
  'intruder': ('Intruder', Icons.emergency),
  'pir': ('Movement detector', Icons.sensor_occupied),
  'contact': ('Door or window contact', Icons.sensor_door),
  'panic': ('Panic alarm', Icons.campaign),
  'tamper': ('Tampering', Icons.back_hand),
  'fault': ('Fault', Icons.warning),
  'technical': ('Technical alarm', Icons.engineering),
  'other': ('Other', Icons.notification_important),
};

IconData alarmKindIcon(String kind) => switch (kind) {
  'motion' => Icons.directions_run,
  'person' => Icons.person,
  'vehicle' => Icons.directions_car,
  'object' => Icons.track_changes,
  'tamper' => Icons.back_hand,
  'input' => Icons.input,
  'door_forced' => Icons.sensor_door,
  'door_held' => Icons.door_front_door,
  'access_denied' => Icons.no_accounts,
  'rule' => Icons.bolt,
  _ => pointKinds[kind]?.$2 ?? Icons.notification_important,
};

ThemeData buildTheme(Brightness brightness) {
  final dark = brightness == Brightness.dark;
  var scheme = ColorScheme.fromSeed(seedColor: _accent, brightness: brightness);
  if (dark) {
    // Dark grey, not black, with surfaces raised by lighter greys.
    scheme = scheme.copyWith(
      surface: const Color(0xFF17191C),
      surfaceContainerLowest: const Color(0xFF111315),
      surfaceContainerLow: const Color(0xFF1C1F22),
      surfaceContainer: const Color(0xFF212428),
      surfaceContainerHigh: const Color(0xFF282B30),
      surfaceContainerHighest: const Color(0xFF30343A),
      onSurface: const Color(0xFFE6E8EB),
      onSurfaceVariant: const Color(0xFFB4BAC1),
    );
  }
  return ThemeData(
    colorScheme: scheme,
    useMaterial3: true,
    visualDensity: VisualDensity.standard,
    extensions: [dark ? StateColors.dark : StateColors.light],
    dividerTheme: DividerThemeData(
      color: scheme.outlineVariant,
      space: 1,
      thickness: 1,
    ),
    cardTheme: CardThemeData(
      elevation: 0,
      color: scheme.surfaceContainerLow,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: scheme.outlineVariant),
      ),
    ),
    navigationRailTheme: NavigationRailThemeData(
      backgroundColor: scheme.surfaceContainerLow,
      labelType: NavigationRailLabelType.all,
    ),
    inputDecorationTheme: const InputDecorationTheme(
      border: OutlineInputBorder(),
      isDense: true,
    ),
  );
}

/// The theme the user picked: follow the system, light or dark.
class ThemeChoice extends ValueNotifier<ThemeMode> {
  ThemeChoice([super.value = ThemeMode.system]);

  static const _key = 'ui.theme';

  static Future<ThemeChoice> load() async {
    final p = await SharedPreferences.getInstance();
    return ThemeChoice(switch (p.getString(_key)) {
      'light' => ThemeMode.light,
      'dark' => ThemeMode.dark,
      _ => ThemeMode.system,
    });
  }

  Future<void> set(ThemeMode mode) async {
    value = mode;
    final p = await SharedPreferences.getInstance();
    await p.setString(_key, mode.name);
  }
}
