import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../state/board.dart';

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
  'tamper' => Icons.back_hand,
  'input' => Icons.input,
  'door_forced' => Icons.sensor_door,
  'door_held' => Icons.door_front_door,
  'access_denied' => Icons.no_accounts,
  'rule' => Icons.bolt,
  'manual' => Icons.campaign,
  _ => pointKinds[kind]?.$2 ?? Icons.notification_important,
};

/// Amax Projects brand colours, as the Amax Portal uses them: charcoal and
/// gold on a warm off-white, or on near-black in the dark theme.
class AmaxBrand {
  static const charcoal = Color(0xFF1A1A1A);
  static const gold = Color(0xFFC9A84C);
  static const goldDeep = Color(0xFF8A6A14);
  static const goldLight = Color(0xFFD9BD6C);
  static const offWhite = Color(0xFFF7F5EF);

  /// The side menu stays charcoal in both themes, like the portal's bar.
  static const rail = Color(0xFF161616);
  static const railText = Color(0xFFB9B2A2);

  /// The Amax Portal's font.
  static const font = 'Inter';

  /// The Amax Projects logo: the gold-on-black oval.
  static const logo = 'assets/brand/amax-projects-logo.png';
}

ThemeData buildTheme(Brightness brightness) {
  final dark = brightness == Brightness.dark;
  final base = ColorScheme.fromSeed(
    seedColor: AmaxBrand.gold,
    brightness: brightness,
  );
  final scheme = dark
      ? base.copyWith(
          primary: AmaxBrand.gold,
          onPrimary: AmaxBrand.charcoal,
          primaryContainer: const Color(0xFF4A3D17),
          onPrimaryContainer: const Color(0xFFF3E2B0),
          secondary: AmaxBrand.goldLight,
          onSecondary: AmaxBrand.charcoal,
          secondaryContainer: const Color(0xFF3D3522),
          onSecondaryContainer: const Color(0xFFF1E2B8),
          tertiary: const Color(0xFF9CC7B4),
          error: const Color(0xFFF4776C),
          onError: AmaxBrand.charcoal,
          errorContainer: const Color(0xFF5C1A14),
          onErrorContainer: const Color(0xFFFFDAD4),
          surface: const Color(0xFF121212),
          onSurface: const Color(0xFFECE7DA),
          onSurfaceVariant: const Color(0xFFA8A08E),
          surfaceContainerLowest: const Color(0xFF0C0C0C),
          surfaceContainerLow: const Color(0xFF1C1C1C),
          surfaceContainer: const Color(0xFF211F1C),
          surfaceContainerHigh: const Color(0xFF2A2824),
          surfaceContainerHighest: const Color(0xFF34302A),
          outline: const Color(0xFF6A6252),
          outlineVariant: const Color(0xFF34302A),
          inverseSurface: const Color(0xFFECE7DA),
          onInverseSurface: AmaxBrand.charcoal,
          inversePrimary: AmaxBrand.goldDeep,
        )
      : base.copyWith(
          primary: AmaxBrand.charcoal,
          onPrimary: Colors.white,
          primaryContainer: const Color(0xFFF3E9CC),
          onPrimaryContainer: const Color(0xFF3D2F00),
          secondary: AmaxBrand.goldDeep,
          onSecondary: Colors.white,
          secondaryContainer: const Color(0xFFF1E4BF),
          onSecondaryContainer: const Color(0xFF3D2F00),
          tertiary: const Color(0xFF197847),
          error: const Color(0xFFB42318),
          onError: Colors.white,
          errorContainer: const Color(0xFFFDE7E4),
          onErrorContainer: const Color(0xFF7A1A12),
          surface: AmaxBrand.offWhite,
          onSurface: AmaxBrand.charcoal,
          onSurfaceVariant: const Color(0xFF6B6455),
          surfaceContainerLowest: Colors.white,
          surfaceContainerLow: Colors.white,
          surfaceContainer: const Color(0xFFF1EEE4),
          surfaceContainerHigh: const Color(0xFFEBE6D8),
          surfaceContainerHighest: const Color(0xFFE4DECD),
          outline: const Color(0xFFB9AF95),
          outlineVariant: const Color(0xFFE7E0CC),
          inverseSurface: AmaxBrand.charcoal,
          onInverseSurface: const Color(0xFFF7F5EF),
          inversePrimary: AmaxBrand.gold,
        );
  final radius = BorderRadius.circular(10);
  var theme = ThemeData(
    colorScheme: scheme,
    useMaterial3: true,
    fontFamily: AmaxBrand.font,
    visualDensity: VisualDensity.standard,
    scaffoldBackgroundColor: scheme.surface,
    extensions: [dark ? StateColors.dark : StateColors.light],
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
      backgroundColor: AmaxBrand.rail,
      labelType: NavigationRailLabelType.all,
      indicatorColor: AmaxBrand.gold.withValues(alpha: 0.18),
      indicatorShape: RoundedRectangleBorder(borderRadius: radius),
      selectedIconTheme: const IconThemeData(color: AmaxBrand.gold, size: 24),
      unselectedIconTheme: const IconThemeData(
        color: AmaxBrand.railText,
        size: 24,
      ),
      selectedLabelTextStyle: const TextStyle(
        fontFamily: AmaxBrand.font,
        color: AmaxBrand.gold,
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
      backgroundColor: dark ? AmaxBrand.rail : Colors.white,
      indicatorColor: dark
          ? AmaxBrand.gold.withValues(alpha: 0.2)
          : scheme.secondaryContainer,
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
        borderSide: BorderSide(
          color: dark ? AmaxBrand.gold : AmaxBrand.goldDeep,
          width: 2,
        ),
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
        foregroundColor: dark ? AmaxBrand.goldLight : AmaxBrand.goldDeep,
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
      indicatorColor: dark ? AmaxBrand.gold : AmaxBrand.goldDeep,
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
          ? AmaxBrand.gold.withValues(alpha: 0.14)
          : scheme.secondaryContainer.withValues(alpha: 0.7),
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
      color: dark ? AmaxBrand.gold : AmaxBrand.goldDeep,
    ),
    floatingActionButtonTheme: const FloatingActionButtonThemeData(
      backgroundColor: AmaxBrand.gold,
      foregroundColor: AmaxBrand.charcoal,
    ),
    tooltipTheme: TooltipThemeData(
      decoration: BoxDecoration(
        color: AmaxBrand.charcoal.withValues(alpha: 0.94),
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
