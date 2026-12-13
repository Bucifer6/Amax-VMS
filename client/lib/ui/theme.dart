import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../state/board.dart';
import 'priority.dart';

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

/// The part of an alarm's source worth showing: a camera's own video
/// input token (VideoSource_1, VideoSourceToken and the like) says
/// nothing to an operator, so it is left out; zone, door, detector and
/// scenario names are kept.
String alarmSourceLabel(String source) =>
    _technicalSource.hasMatch(source.trim()) ? '' : source.trim();

final _technicalSource = RegExp(
  r'^(video ?source|vs|source|videosourceconfig(uration)?|vsconf|'
  r'videoanalyticsconfig(uration)?|channel)[ _-]?(token)?[ _-]?\d*$',
  caseSensitive: false,
);

String alarmKindLabel(String kind) => switch (kind) {
  'motion' => 'Motion',
  'person' => 'Person',
  'vehicle' => 'Vehicle',
  'object' => 'Detection',
  'line_crossing' => 'Line crossing',
  'intrusion' => 'Area intrusion',
  'loitering' => 'Loitering',
  'crowd' => 'Crowd',
  'left_object' => 'Object left behind',
  'tamper' => 'Tampering',
  'input' => 'Input',
  'door_forced' => 'Door forced',
  'door_held' => 'Door held open',
  'access_denied' => 'Access denied',
  'rule' => 'Raised by a rule',
  'manual' => 'Raised by an operator',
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
  'line_crossing' => Icons.linear_scale,
  'intrusion' => Icons.fence,
  'loitering' => Icons.hourglass_bottom,
  'crowd' => Icons.groups,
  'left_object' => Icons.luggage,
  'tamper' => Icons.back_hand,
  'input' => Icons.input,
  'door_forced' => Icons.sensor_door,
  'door_held' => Icons.door_front_door,
  'access_denied' => Icons.no_accounts,
  'rule' => Icons.bolt,
  'manual' => Icons.campaign,
  _ => pointKinds[kind]?.$2 ?? Icons.notification_important,
};

/// Amax brand colours: the navy and white of the Amax logo and app icon
/// (navy sampled from the logo as #003E79), on cool white in the light
/// theme or deep navy in the dark one.
class AmaxBrand {
  /// Amax navy, from the logo.
  static const navy = Color(0xFF003E79);
  static const navyDark = Color(0xFF002A54);

  /// A brighter Amax blue for highlights (selected tiles, ticks, borders):
  /// it reads at 4:1 or better on white, on black video and on the dark
  /// theme's navy.
  static const accent = Color(0xFF2F7FD8);

  /// Light blue for text and lines on dark backgrounds.
  static const accentLight = Color(0xFF9CC3EE);

  /// Near-black with a touch of navy, for text on light backgrounds.
  static const ink = Color(0xFF0F1E33);
  static const offWhite = Color(0xFFF4F6FA);

  /// The side menu and sign-in panel: Amax navy, white text.
  static const rail = navy;
  static const railText = Color(0xFFC3D3E8);

  /// The Amax Portal's font.
  static const font = 'Inter';

  /// The Amax logo: white oval, navy "amax", with a thin navy ring so it
  /// also shows on white.
  static const logo = 'assets/brand/amax-logo.png';

  // Names from the earlier black-and-gold theme, kept so screens (and
  // branches still in flight) build unchanged. They now give the navy
  // theme's colours.
  static const gold = accent;
  static const goldDeep = navy;
  static const goldLight = accentLight;
  static const charcoal = ink;
}

ThemeData buildTheme(Brightness brightness) {
  final dark = brightness == Brightness.dark;
  final base = ColorScheme.fromSeed(
    seedColor: AmaxBrand.navy,
    brightness: brightness,
  );
  final scheme = dark
      ? base.copyWith(
          primary: AmaxBrand.accentLight,
          onPrimary: const Color(0xFF00264D),
          primaryContainer: const Color(0xFF123A66),
          onPrimaryContainer: const Color(0xFFD6E6F8),
          secondary: const Color(0xFF8FB4DC),
          onSecondary: const Color(0xFF00264D),
          secondaryContainer: const Color(0xFF1A3556),
          onSecondaryContainer: const Color(0xFFD6E6F8),
          tertiary: const Color(0xFF8FD3B4),
          error: const Color(0xFFF4776C),
          onError: const Color(0xFF3B0A06),
          errorContainer: const Color(0xFF5C1A14),
          onErrorContainer: const Color(0xFFFFDAD4),
          surface: const Color(0xFF0B1628),
          onSurface: const Color(0xFFE6ECF5),
          onSurfaceVariant: const Color(0xFF9AA9BF),
          surfaceContainerLowest: const Color(0xFF07101E),
          surfaceContainerLow: const Color(0xFF111F34),
          surfaceContainer: const Color(0xFF15253C),
          surfaceContainerHigh: const Color(0xFF1B2D47),
          surfaceContainerHighest: const Color(0xFF233752),
          outline: const Color(0xFF516582),
          outlineVariant: const Color(0xFF233752),
          inverseSurface: const Color(0xFFE6ECF5),
          onInverseSurface: AmaxBrand.ink,
          inversePrimary: AmaxBrand.navy,
        )
      : base.copyWith(
          primary: AmaxBrand.navy,
          onPrimary: Colors.white,
          primaryContainer: const Color(0xFFD9E6F6),
          onPrimaryContainer: const Color(0xFF00264D),
          secondary: const Color(0xFF285C93),
          onSecondary: Colors.white,
          secondaryContainer: const Color(0xFFDDE8F5),
          onSecondaryContainer: const Color(0xFF00264D),
          tertiary: const Color(0xFF197847),
          error: const Color(0xFFB42318),
          onError: Colors.white,
          errorContainer: const Color(0xFFFDE7E4),
          onErrorContainer: const Color(0xFF7A1A12),
          surface: AmaxBrand.offWhite,
          onSurface: AmaxBrand.ink,
          onSurfaceVariant: const Color(0xFF5A6678),
          surfaceContainerLowest: Colors.white,
          surfaceContainerLow: Colors.white,
          surfaceContainer: const Color(0xFFEDF1F7),
          surfaceContainerHigh: const Color(0xFFE6EBF3),
          surfaceContainerHighest: const Color(0xFFDDE4EE),
          outline: const Color(0xFFA3B1C5),
          outlineVariant: const Color(0xFFDCE3ED),
          inverseSurface: AmaxBrand.ink,
          onInverseSurface: AmaxBrand.offWhite,
          inversePrimary: AmaxBrand.accentLight,
        );
  final radius = BorderRadius.circular(10);
  var theme = ThemeData(
    colorScheme: scheme,
    useMaterial3: true,
    fontFamily: AmaxBrand.font,
    visualDensity: VisualDensity.standard,
    scaffoldBackgroundColor: scheme.surface,
    extensions: [
      dark ? StateColors.dark : StateColors.light,
      dark ? PriorityColors.dark : PriorityColors.light,
    ],
    dividerTheme: DividerThemeData(
      color: scheme.outlineVariant,
      space: 1,
      thickness: 1,
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: scheme.surface,
      surfaceTintColor: Colors.transparent,
      scrolledUnderElevation: 0,
      elevation: 0,
      centerTitle: false,
      titleSpacing: 20,
      titleTextStyle: TextStyle(
        fontFamily: AmaxBrand.font,
        fontSize: 20,
        fontWeight: FontWeight.w700,
        color: scheme.onSurface,
        letterSpacing: 0.2,
      ),
      shape: Border(bottom: BorderSide(color: scheme.outlineVariant)),
    ),
    cardTheme: CardThemeData(
      elevation: 0,
      color: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: scheme.outlineVariant),
      ),
    ),
    navigationRailTheme: NavigationRailThemeData(
      backgroundColor: dark ? const Color(0xFF0E2747) : AmaxBrand.rail,
      labelType: NavigationRailLabelType.all,
      indicatorColor: Colors.white.withValues(alpha: 0.16),
      indicatorShape: RoundedRectangleBorder(borderRadius: radius),
      selectedIconTheme: const IconThemeData(color: Colors.white, size: 24),
      unselectedIconTheme: const IconThemeData(
        color: AmaxBrand.railText,
        size: 24,
      ),
      selectedLabelTextStyle: const TextStyle(
        fontFamily: AmaxBrand.font,
        color: Colors.white,
        fontSize: 12,
        fontWeight: FontWeight.w600,
      ),
      unselectedLabelTextStyle: const TextStyle(
        fontFamily: AmaxBrand.font,
        color: AmaxBrand.railText,
        fontSize: 12,
        fontWeight: FontWeight.w500,
      ),
    ),
    navigationBarTheme: NavigationBarThemeData(
      backgroundColor: dark ? scheme.surfaceContainerLow : Colors.white,
      indicatorColor: scheme.secondaryContainer,
      surfaceTintColor: Colors.transparent,
    ),
    inputDecorationTheme: InputDecorationTheme(
      border: OutlineInputBorder(borderRadius: radius),
      enabledBorder: OutlineInputBorder(
        borderRadius: radius,
        borderSide: BorderSide(color: scheme.outline),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: radius,
        borderSide: BorderSide(color: scheme.primary, width: 2),
      ),
      isDense: true,
      filled: true,
      fillColor: scheme.surfaceContainerLowest,
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        shape: RoundedRectangleBorder(borderRadius: radius),
        textStyle: const TextStyle(
          fontFamily: AmaxBrand.font,
          fontWeight: FontWeight.w600,
          fontSize: 14,
        ),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        shape: RoundedRectangleBorder(borderRadius: radius),
        side: BorderSide(color: scheme.outline),
        foregroundColor: scheme.onSurface,
        textStyle: const TextStyle(
          fontFamily: AmaxBrand.font,
          fontWeight: FontWeight.w600,
          fontSize: 14,
        ),
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        foregroundColor: scheme.primary,
        textStyle: const TextStyle(
          fontFamily: AmaxBrand.font,
          fontWeight: FontWeight.w600,
          fontSize: 14,
        ),
      ),
    ),
    segmentedButtonTheme: SegmentedButtonThemeData(
      style: ButtonStyle(
        shape: WidgetStatePropertyAll(
          RoundedRectangleBorder(borderRadius: radius),
        ),
        side: WidgetStatePropertyAll(BorderSide(color: scheme.outline)),
      ),
    ),
    chipTheme: ChipThemeData(
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
      side: BorderSide(color: scheme.outlineVariant),
    ),
    tabBarTheme: TabBarThemeData(
      indicatorColor: scheme.primary,
      labelColor: scheme.onSurface,
      unselectedLabelColor: scheme.onSurfaceVariant,
      dividerColor: scheme.outlineVariant,
      labelStyle: const TextStyle(
        fontFamily: AmaxBrand.font,
        fontWeight: FontWeight.bold,
        fontSize: 15,
      ),
      unselectedLabelStyle: const TextStyle(
        fontFamily: AmaxBrand.font,
        fontSize: 14,
        fontWeight: FontWeight.w500,
      ),
    ),
    listTileTheme: ListTileThemeData(
      shape: RoundedRectangleBorder(borderRadius: radius),
      selectedColor: scheme.onSurface,
      selectedTileColor: dark
          ? AmaxBrand.accent.withValues(alpha: 0.18)
          : scheme.secondaryContainer.withValues(alpha: 0.8),
    ),
    dialogTheme: DialogThemeData(
      backgroundColor: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(16)),
    ),
    popupMenuTheme: PopupMenuThemeData(
      color: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: radius,
        side: BorderSide(color: scheme.outlineVariant),
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(borderRadius: radius),
    ),
    progressIndicatorTheme: ProgressIndicatorThemeData(
      color: dark ? AmaxBrand.accentLight : AmaxBrand.navy,
    ),
    floatingActionButtonTheme: FloatingActionButtonThemeData(
      backgroundColor: scheme.primary,
      foregroundColor: scheme.onPrimary,
    ),
    tooltipTheme: TooltipThemeData(
      decoration: BoxDecoration(
        color: AmaxBrand.ink.withValues(alpha: 0.94),
        borderRadius: BorderRadius.circular(6),
      ),
      textStyle: const TextStyle(
        fontFamily: AmaxBrand.font,
        color: Colors.white,
        fontSize: 13,
      ),
    ),
  );
  // Inter at the portal's sizes, a touch tighter than Material's default.
  final typo = Typography.material2021();
  theme = theme.copyWith(
    textTheme: (dark ? typo.white : typo.black)
        .merge(typo.englishLike)
        .apply(
          fontFamily: AmaxBrand.font,
          fontSizeFactor: 0.96,
          bodyColor: scheme.onSurface,
          displayColor: scheme.onSurface,
        ),
  );
  return theme;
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
