import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../state/board.dart';
import 'priority.dart';

/// The spacing scale. Gaps and padding use these steps so pages line up;
/// most are multiples of 4.
abstract final class Space {
  static const double xxs = 2;
  static const double xs = 4;

  /// Between an icon and its words.
  static const double iconGap = 6;
  static const double sm = 8;
  static const double md = 12;
  static const double lg = 16;
  static const double xl = 24;
  static const double xxl = 32;
}

/// How round corners are.
abstract final class Corners {
  /// Badges and tooltips.
  static const double small = 6;

  /// Video tiles.
  static const double tile = 8;

  /// Buttons, fields and list rows.
  static const double medium = 10;

  /// Cards.
  static const double large = 12;

  /// Dialogs.
  static const double dialog = 16;

  /// Pills and chips that are fully round at the ends.
  static const double pill = 20;
}

/// The smallest side of anything to click or tap: 24 for a mouse
/// (WCAG 2.2) and 48 for a finger (Material).
abstract final class Targets {
  static const double pointer = 24;
  static const double touch = 48;
}

/// Whether people use this app with their fingers: phones and tablets.
bool touchFirst(BuildContext context) => switch (Theme.of(context).platform) {
  TargetPlatform.android || TargetPlatform.iOS => true,
  _ => false,
};

/// The smallest side for something to click or tap on this device.
double minTarget(BuildContext context) =>
    touchFirst(context) ? Targets.touch : Targets.pointer;

/// Compact spacing for a mouse, where a crowded panel needs the room,
/// but standard on touch screens so every target stays 48 px.
VisualDensity compactDensity(BuildContext context) =>
    touchFirst(context) ? VisualDensity.standard : VisualDensity.compact;

/// Whether words are set large (130% or more), so rows that hold words
/// and buttons side by side should stack them instead.
bool largeText(BuildContext context) =>
    MediaQuery.textScalerOf(context).scale(10) >= 13;

/// How strongly a state colour tints the pill or button behind its
/// words. The contrast test checks the words still read on it.
const statusTintAlpha = 0.14;

/// [color] as a pale tint, behind words or an icon in [color].
Color statusTint(Color color) => color.withValues(alpha: statusTintAlpha);

/// Type styles that the text theme has no slot for.
abstract final class AmaxType {
  /// Words typed in a field: a touch larger than body text, so they read
  /// easily as they are typed.
  static const field = TextStyle(fontSize: 16);

  /// Codes, keys and addresses, where every character counts.
  static const code = TextStyle(fontFamily: 'monospace', fontSize: 13);
}

/// Colours for words, marks and lines drawn over video. The picture is
/// dark whatever the theme, so these are fixed and light.
abstract final class VideoColors {
  /// Behind the tiles of a wall.
  static const backdrop = Color(0xFF091015);

  /// An empty tile in the view editor.
  static const emptyTile = Color(0xFF16222B);

  /// Behind the words along a tile's top edge, fading to clear.
  static const scrim = Color(0xB3000000);

  /// Behind small words on a band over the picture.
  static const shade = Color(0x99000000);

  /// Panels over the picture, such as the PTZ pad.
  static const panel = Color(0xFF242424);

  /// Words and icons.
  static const text = Colors.white;

  /// An error over the picture.
  static const error = Color(0xFFFFB4AB);

  /// A control that is on, such as sound or a zoom box drawn backwards.
  static const on = AmaxBrand.accentLight;

  /// A mark or line that has to show on light and dark picture alike.
  static const mark = AmaxBrand.accent;

  /// The bell on a tile armed for alarms.
  static const armed = Color(0xFFFFC94D);

  /// Behind the Talk button while the microphone goes to the camera
  /// (white on it is 5:1).
  static const talking = Color(0xFFD32F2F);

  /// Boxes round what analytics found: people, vehicles, motion and
  /// anything else.
  static const person = Color(0xFF4CC38A);
  static const vehicle = Color(0xFF5AB0FF);
  static const motion = Color(0xFFE5AD4A);
  static const other = Color(0xFFD38CFF);
}

/// Colours that carry a meaning, so every screen uses the same ones.
/// Each is always shown with a word or icon too, never alone. Every one
/// reads at WCAG AA (4.5:1) as words on the theme's surfaces and on its
/// own [statusTint]; test/design_test.dart checks it.
class StateColors extends ThemeExtension<StateColors> {
  const StateColors({
    required this.alarm,
    required this.motion,
    required this.offline,
    required this.normal,
    required this.recording,
    required this.fault,
    required this.selected,
    required this.recordedVideo,
    required this.motionVideo,
    required this.personVideo,
    required this.vehicleVideo,
    required this.analyticsVideo,
  });

  final Color alarm, motion, offline, normal, recording;

  /// The recordings timeline: recorded video (drawn a little shorter
  /// than the bar), and motion, people, vehicles and other analytics
  /// over it (the full bar). Each reads at 3:1 or more on the bar's
  /// track (surfaceContainerHighest), which means not recorded, and
  /// always comes with its icon and word in the key and tooltips.
  final Color recordedVideo, motionVideo, personVideo, vehicleVideo;

  /// Analytics other than people and vehicles: objects, line crossing,
  /// loitering and crowds.
  final Color analyticsVideo;

  /// A detector, link or device that is not working.
  final Color fault;

  /// What is picked: a selected tile, card or layout.
  final Color selected;

  static const light = StateColors(
    alarm: Color(0xFFB32424),
    motion: Color(0xFF135EB2),
    offline: Color(0xFF575C62),
    normal: Color(0xFF286C2B),
    recording: Color(0xFFB32424),
    fault: Color(0xFF865000),
    selected: AmaxBrand.accent,
    recordedVideo: Color(0xFF3A6F9E),
    motionVideo: Color(0xFFC0002F),
    personVideo: Color(0xFF1B7A43),
    vehicleVideo: Color(0xFF7A3FB8),
    analyticsVideo: Color(0xFF9A5800),
  );

  // Lighter, softer versions for dark backgrounds. Also used over video.
  static const dark = StateColors(
    alarm: Color(0xFFEF7A7A),
    motion: Color(0xFF7DB3F0),
    offline: Color(0xFF9AA0A6),
    normal: Color(0xFF81C784),
    recording: Color(0xFFEF7A7A),
    fault: Color(0xFFFFB74D),
    selected: AmaxBrand.accent,
    recordedVideo: Color(0xFF6FA3D6),
    motionVideo: Color(0xFFFF6B81),
    personVideo: Color(0xFF5CCB8A),
    vehicleVideo: Color(0xFFC59BF2),
    analyticsVideo: Color(0xFFE8B04A),
  );

  /// For a dimmed control room (ISA-101): what is normal or working,
  /// recording included, is grey, and colour is kept for what needs
  /// someone: alarms red, faults amber, offline violet, motion blue.
  static const controlRoom = StateColors(
    alarm: Color(0xFFFF6B6B),
    motion: Color(0xFF8AB4E0),
    offline: Color(0xFFB7A3D6),
    normal: Color(0xFF9AA0A8),
    recording: Color(0xFF9AA0A8),
    fault: Color(0xFFF2B35B),
    selected: Color(0xFFD5D9DE),
    // Recorded video is normal, so a quiet grey blue.
    recordedVideo: Color(0xFF7F95AC),
    motionVideo: Color(0xFFFF7088),
    personVideo: Color(0xFF6CC594),
    vehicleVideo: Color(0xFFBFA0E8),
    analyticsVideo: Color(0xFFE2B055),
  );

  /// The state colours over video, which is dark in every theme.
  static const video = dark;

  Color of(Attention a) => switch (a) {
    Attention.alarm => alarm,
    Attention.motion => motion,
    Attention.offline => offline,
    Attention.normal => normal,
    Attention.unknown => offline,
  };

  static StateColors read(BuildContext context) {
    final theme = Theme.of(context);
    return theme.extension<StateColors>() ??
        (theme.brightness == Brightness.dark ? dark : light);
  }

  @override
  StateColors copyWith({
    Color? alarm,
    Color? motion,
    Color? offline,
    Color? normal,
    Color? recording,
    Color? fault,
    Color? selected,
    Color? recordedVideo,
    Color? motionVideo,
    Color? personVideo,
    Color? vehicleVideo,
    Color? analyticsVideo,
  }) => StateColors(
    alarm: alarm ?? this.alarm,
    motion: motion ?? this.motion,
    offline: offline ?? this.offline,
    normal: normal ?? this.normal,
    recording: recording ?? this.recording,
    fault: fault ?? this.fault,
    selected: selected ?? this.selected,
    recordedVideo: recordedVideo ?? this.recordedVideo,
    motionVideo: motionVideo ?? this.motionVideo,
    personVideo: personVideo ?? this.personVideo,
    vehicleVideo: vehicleVideo ?? this.vehicleVideo,
    analyticsVideo: analyticsVideo ?? this.analyticsVideo,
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
          fault: Color.lerp(fault, other.fault, t)!,
          selected: Color.lerp(selected, other.selected, t)!,
          recordedVideo: Color.lerp(recordedVideo, other.recordedVideo, t)!,
          motionVideo: Color.lerp(motionVideo, other.motionVideo, t)!,
          personVideo: Color.lerp(personVideo, other.personVideo, t)!,
          vehicleVideo: Color.lerp(vehicleVideo, other.vehicleVideo, t)!,
          analyticsVideo: Color.lerp(analyticsVideo, other.analyticsVideo, t)!,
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
  return contrastRatio(Colors.white, fill) >= contrastRatio(dark, fill)
      ? Colors.white
      : dark;
}

/// The contrast ratio of two colours, as WCAG works it out: 1 to 21.
double contrastRatio(Color a, Color b) {
  final la = a.computeLuminance(), lb = b.computeLuminance();
  return (math.max(la, lb) + 0.05) / (math.min(la, lb) + 0.05);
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

/// Amber for faults (a detector or link that is not working), from the
/// theme's [StateColors].
Color faultColor(BuildContext context) => StateColors.read(context).fault;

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

/// The app's name and mark, in one place so a rebrand is one edit.
/// Program files, services and folders keep their amaxvms names, so
/// installs update in place.
abstract final class AppBrand {
  /// What the app is called wherever people see it.
  static const name = 'Watchglass';

  /// The words under the name on the sign-in screen.
  static const tagline = 'Video management';

  /// The mark: a glass lens on a deep blue tile, as on the app icon.
  /// The drawing is assets/brand/app-mark.svg.
  static const mark = 'assets/brand/app-mark.png';
}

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

  /// The app's mark (see [AppBrand]); the Amax oval is no longer used.
  static const logo = AppBrand.mark;

  // Names from the earlier black-and-gold theme, kept so screens (and
  // branches still in flight) build unchanged. They now give the navy
  // theme's colours.
  static const gold = accent;
  static const goldDeep = navy;
  static const goldLight = accentLight;
  static const charcoal = ink;
}

/// The glass look: a still backdrop of soft colour glows behind every
/// page, with see-through panels, cards and bars over it and a thin
/// light edge round them, so the app looks like frosted glass.
///
/// It is made to cost next to nothing to draw. There is no live blur
/// (BackdropFilter), which would make the graphics card blur everything
/// behind a panel on every video frame: the panels are tinted see-through
/// fills, and the glows are plain gradients drawn once per page and kept
/// in their own layer, so video and other updates never redraw them.
/// Nothing animates. The control room theme has no glass: it stays flat
/// and plain (ISA-101).
class GlassLook extends ThemeExtension<GlassLook> {
  const GlassLook({
    required this.base,
    required this.baseEnd,
    required this.glow,
    required this.glowEnd,
    required this.panel,
    required this.bar,
    required this.edge,
    required this.sheen,
  });

  /// The backdrop: a gradient from [base] (top left) to [baseEnd]
  /// (bottom right), with a soft [glow] at the top left and [glowEnd] at
  /// the bottom right.
  final Color base, baseEnd, glow, glowEnd;

  /// Cards and panels: see-through, so the backdrop tints them.
  final Color panel;

  /// The top bar and the phone's bottom bar.
  final Color bar;

  /// The thin light line round panels, as on the edge of glass.
  final Color edge;

  /// The light across the top half of a filled button.
  final Color sheen;

  static const light = GlassLook(
    base: Color(0xFFF3F6FB),
    baseEnd: Color(0xFFE6ECF6),
    glow: Color(0x667FB6F5),
    glowEnd: Color(0x52B9A8F5),
    panel: Color(0xB8FFFFFF),
    bar: Color(0x99FFFFFF),
    edge: Color(0xE6FFFFFF),
    sheen: Color(0x33FFFFFF),
  );

  static const dark = GlassLook(
    base: Color(0xFF0A1426),
    baseEnd: Color(0xFF0C1C36),
    glow: Color(0x472F7FD8),
    glowEnd: Color(0x2E7C5CFF),
    panel: Color(0x8C16273F),
    bar: Color(0x990B1628),
    edge: Color(0x1FFFFFFF),
    sheen: Color(0x29FFFFFF),
  );

  /// The look of [context]'s theme, or null in a theme without glass.
  static GlassLook? of(BuildContext context) =>
      Theme.of(context).extension<GlassLook>();

  @override
  GlassLook copyWith({
    Color? base,
    Color? baseEnd,
    Color? glow,
    Color? glowEnd,
    Color? panel,
    Color? bar,
    Color? edge,
    Color? sheen,
  }) => GlassLook(
    base: base ?? this.base,
    baseEnd: baseEnd ?? this.baseEnd,
    glow: glow ?? this.glow,
    glowEnd: glowEnd ?? this.glowEnd,
    panel: panel ?? this.panel,
    bar: bar ?? this.bar,
    edge: edge ?? this.edge,
    sheen: sheen ?? this.sheen,
  );

  @override
  GlassLook lerp(GlassLook? other, double t) => other == null
      ? this
      : GlassLook(
          base: Color.lerp(base, other.base, t)!,
          baseEnd: Color.lerp(baseEnd, other.baseEnd, t)!,
          glow: Color.lerp(glow, other.glow, t)!,
          glowEnd: Color.lerp(glowEnd, other.glowEnd, t)!,
          panel: Color.lerp(panel, other.panel, t)!,
          bar: Color.lerp(bar, other.bar, t)!,
          edge: Color.lerp(edge, other.edge, t)!,
          sheen: Color.lerp(sheen, other.sheen, t)!,
        );
}

/// The glass backdrop behind [child]: the theme's gradient and glows, or
/// its plain background in a theme without glass. Every page gets one
/// (see [GlassPageTransitionsBuilder]), so the pages' own Scaffolds can
/// be see-through.
class GlassBackdrop extends StatelessWidget {
  const GlassBackdrop({super.key, required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    final look = GlassLook.of(context);
    if (look == null) {
      return ColoredBox(
        color: Theme.of(context).colorScheme.surface,
        child: child,
      );
    }
    return DecoratedBox(
      decoration: BoxDecoration(
        gradient: LinearGradient(
          begin: Alignment.topLeft,
          end: Alignment.bottomRight,
          colors: [look.base, look.baseEnd],
        ),
      ),
      child: DecoratedBox(
        decoration: BoxDecoration(
          gradient: RadialGradient(
            center: const Alignment(-0.85, -1.15),
            radius: 1.25,
            colors: [look.glow, look.glow.withValues(alpha: 0)],
          ),
        ),
        child: DecoratedBox(
          decoration: BoxDecoration(
            gradient: RadialGradient(
              center: const Alignment(1.1, 1.2),
              radius: 1.1,
              colors: [look.glowEnd, look.glowEnd.withValues(alpha: 0)],
            ),
          ),
          // The page repaints in its own layer, so the glows are drawn
          // once and never again while video plays.
          child: RepaintBoundary(child: child),
        ),
      ),
    );
  }
}

/// The fill of a side pane or list that sits on the page, such as the
/// camera list or the alarm queue: see-through glass where the theme has
/// it, else the theme's low surface.
Color paneColor(BuildContext context) =>
    GlassLook.of(context)?.panel ??
    Theme.of(context).colorScheme.surfaceContainerLow;

/// The platform's own page transition, with the [GlassBackdrop] under
/// the page, so each page brings its own backdrop and a page coming in
/// never shows the one behind through it.
class GlassPageTransitionsBuilder extends PageTransitionsBuilder {
  const GlassPageTransitionsBuilder(this.inner);

  final PageTransitionsBuilder inner;

  @override
  Duration get transitionDuration => inner.transitionDuration;

  @override
  Duration get reverseTransitionDuration => inner.reverseTransitionDuration;

  @override
  DelegatedTransitionBuilder? get delegatedTransition =>
      inner.delegatedTransition;

  @override
  Widget buildTransitions<T>(
    PageRoute<T> route,
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) => inner.buildTransitions(
    route,
    context,
    animation,
    secondaryAnimation,
    GlassBackdrop(child: child),
  );
}

/// The light across the top of a filled button, so it looks lit from
/// above. A see-through gradient, so the press ripple still shows.
Widget _sheen(Color sheen, Widget? child) => DecoratedBox(
  decoration: BoxDecoration(
    gradient: LinearGradient(
      begin: Alignment.topCenter,
      end: Alignment.bottomCenter,
      colors: [sheen, sheen.withValues(alpha: 0)],
      stops: const [0, 0.6],
    ),
  ),
  child: child,
);

/// The app's theme. [controlRoom] gives the dark control room look
/// whatever [brightness] says.
ThemeData buildTheme(Brightness brightness, {bool controlRoom = false}) {
  final room = controlRoom;
  final dark = room || brightness == Brightness.dark;
  final base = ColorScheme.fromSeed(
    seedColor: room ? const Color(0xFF5F6670) : AmaxBrand.navy,
    brightness: dark ? Brightness.dark : Brightness.light,
  );
  final scheme = room
      ? _controlRoomScheme(base)
      : dark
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
          outline: const Color(0xFF7088AA),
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
          tertiary: const Color(0xFF176D41),
          error: const Color(0xFFB42318),
          onError: Colors.white,
          errorContainer: const Color(0xFFFDE7E4),
          onErrorContainer: const Color(0xFF7A1A12),
          surface: AmaxBrand.offWhite,
          onSurface: AmaxBrand.ink,
          onSurfaceVariant: const Color(0xFF525D6E),
          surfaceContainerLowest: Colors.white,
          surfaceContainerLow: Colors.white,
          surfaceContainer: const Color(0xFFEDF1F7),
          surfaceContainerHigh: const Color(0xFFE6EBF3),
          surfaceContainerHighest: const Color(0xFFDDE4EE),
          outline: const Color(0xFF62789A),
          outlineVariant: const Color(0xFFDCE3ED),
          inverseSurface: AmaxBrand.ink,
          onInverseSurface: AmaxBrand.offWhite,
          inversePrimary: AmaxBrand.accentLight,
        );
  final radius = BorderRadius.circular(Corners.medium);
  final states = room
      ? StateColors.controlRoom
      : dark
      ? StateColors.dark
      : StateColors.light;
  final priorities = room
      ? PriorityColors.controlRoom
      : dark
      ? PriorityColors.dark
      : PriorityColors.light;
  // The side menu: Amax navy, or near-black grey in the control room.
  final rail = room
      ? const Color(0xFF111315)
      : dark
      ? const Color(0xFF0E2747)
      : AmaxBrand.rail;
  final railText = room ? const Color(0xFF9AA0A8) : AmaxBrand.railText;
  final railSelected = room ? const Color(0xFFE3E6EA) : Colors.white;
  // Glass in the light and dark themes; the control room stays flat.
  final glass = room ? null : (dark ? GlassLook.dark : GlassLook.light);
  final edge = glass?.edge ?? scheme.outlineVariant;
  // Cards and panels: see-through on glass, so the backdrop tints them,
  // with a light edge; on light glass a faint outline under it as well,
  // so a white card still has an edge on a pale page.
  final cardSide = glass == null
      ? BorderSide(color: scheme.outlineVariant)
      : BorderSide(
          color: dark
              ? edge
              : Color.alphaBlend(
                  edge.withValues(alpha: 0.4),
                  scheme.outlineVariant,
                ),
        );
  const buttonText = TextStyle(
    fontFamily: AmaxBrand.font,
    fontWeight: FontWeight.w600,
    fontSize: 14,
  );
  var theme = ThemeData(
    colorScheme: scheme,
    useMaterial3: true,
    fontFamily: AmaxBrand.font,
    visualDensity: VisualDensity.standard,
    // On glass every page brings its own backdrop (see
    // GlassPageTransitionsBuilder), so Scaffolds are see-through.
    scaffoldBackgroundColor: glass == null
        ? scheme.surface
        : Colors.transparent,
    extensions: [states, priorities, ?glass],
    pageTransitionsTheme: glass == null
        ? const PageTransitionsTheme()
        : PageTransitionsTheme(
            builders: {
              for (final e in const PageTransitionsTheme().builders.entries)
                e.key: GlassPageTransitionsBuilder(e.value),
            },
          ),
    dividerTheme: DividerThemeData(
      color: scheme.outlineVariant,
      space: 1,
      thickness: 1,
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: glass?.bar ?? scheme.surface,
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
      shape: Border(bottom: cardSide),
    ),
    cardTheme: CardThemeData(
      elevation: 0,
      color: glass?.panel ?? scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(Corners.large),
        side: cardSide,
      ),
    ),
    navigationRailTheme: NavigationRailThemeData(
      backgroundColor: rail,
      labelType: NavigationRailLabelType.all,
      indicatorColor: railSelected.withValues(alpha: room ? 0.12 : 0.16),
      indicatorShape: RoundedRectangleBorder(borderRadius: radius),
      selectedIconTheme: IconThemeData(color: railSelected, size: 24),
      unselectedIconTheme: IconThemeData(color: railText, size: 24),
      selectedLabelTextStyle: TextStyle(
        fontFamily: AmaxBrand.font,
        color: railSelected,
        fontSize: 12,
        fontWeight: FontWeight.w600,
      ),
      unselectedLabelTextStyle: TextStyle(
        fontFamily: AmaxBrand.font,
        color: railText,
        fontSize: 12,
        fontWeight: FontWeight.w500,
      ),
    ),
    navigationBarTheme: NavigationBarThemeData(
      backgroundColor:
          glass?.bar ?? (dark ? scheme.surfaceContainerLow : Colors.white),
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
      fillColor: glass == null
          ? scheme.surfaceContainerLowest
          : scheme.surfaceContainerLowest.withValues(alpha: dark ? 0.7 : 0.85),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        shape: RoundedRectangleBorder(borderRadius: radius),
        textStyle: buttonText,
        backgroundBuilder: glass == null
            ? null
            : (context, states, child) => states.contains(WidgetState.disabled)
                  ? child!
                  : _sheen(glass.sheen, child),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        shape: RoundedRectangleBorder(borderRadius: radius),
        side: BorderSide(color: scheme.outline),
        foregroundColor: scheme.onSurface,
        textStyle: buttonText,
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        foregroundColor: scheme.primary,
        textStyle: buttonText,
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
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(Corners.tile),
      ),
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
      selectedTileColor: room
          ? states.selected.withValues(alpha: 0.12)
          : dark
          ? AmaxBrand.accent.withValues(alpha: 0.18)
          : scheme.secondaryContainer.withValues(alpha: 0.8),
    ),
    // Dialogs and menus stay solid: with no blur behind them, words on
    // a see-through panel would fight with whatever is under it.
    dialogTheme: DialogThemeData(
      backgroundColor: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(Corners.dialog),
        side: glass == null ? BorderSide.none : cardSide,
      ),
    ),
    popupMenuTheme: PopupMenuThemeData(
      color: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(borderRadius: radius, side: cardSide),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(borderRadius: radius),
      // Every message can be closed by hand, not only by waiting.
      showCloseIcon: true,
    ),
    progressIndicatorTheme: ProgressIndicatorThemeData(color: scheme.primary),
    floatingActionButtonTheme: FloatingActionButtonThemeData(
      backgroundColor: scheme.primary,
      foregroundColor: scheme.onPrimary,
    ),
    tooltipTheme: TooltipThemeData(
      decoration: BoxDecoration(
        color: (room ? const Color(0xFF34383D) : AmaxBrand.ink).withValues(
          alpha: 0.94,
        ),
        borderRadius: BorderRadius.circular(Corners.small),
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
  // Fields draw typed words in bodyLarge: keep it at 16 px, so a phone
  // does not zoom in when a field takes focus and typed words read well.
  theme = theme.copyWith(
    textTheme: theme.textTheme.copyWith(
      bodyLarge: theme.textTheme.bodyLarge?.copyWith(fontSize: 16),
    ),
  );
  return theme;
}

/// The control room look (ISA-101): low-luminance neutral greys, soft
/// off-white words so a dimmed room keeps its night vision, and no
/// colour in the chrome, so the colour that remains means something is
/// wrong.
ColorScheme _controlRoomScheme(ColorScheme base) => base.copyWith(
  primary: const Color(0xFFB4BEC9),
  onPrimary: const Color(0xFF16181B),
  primaryContainer: const Color(0xFF33393F),
  onPrimaryContainer: const Color(0xFFDDE1E6),
  secondary: const Color(0xFFA9B0B8),
  onSecondary: const Color(0xFF16181B),
  secondaryContainer: const Color(0xFF2C3136),
  onSecondaryContainer: const Color(0xFFDDE1E6),
  tertiary: const Color(0xFFA9B0B8),
  onTertiary: const Color(0xFF16181B),
  error: const Color(0xFFF28B82),
  onError: const Color(0xFF3B0A06),
  errorContainer: const Color(0xFF5C1A14),
  onErrorContainer: const Color(0xFFFFDAD4),
  surface: const Color(0xFF16181B),
  onSurface: const Color(0xFFC8CCD1),
  onSurfaceVariant: const Color(0xFF9CA2AA),
  surfaceContainerLowest: const Color(0xFF0F1113),
  surfaceContainerLow: const Color(0xFF1B1E21),
  surfaceContainer: const Color(0xFF202326),
  surfaceContainerHigh: const Color(0xFF26292D),
  surfaceContainerHighest: const Color(0xFF2E3236),
  outline: const Color(0xFF6A7179),
  outlineVariant: const Color(0xFF2E3236),
  inverseSurface: const Color(0xFFC8CCD1),
  onInverseSurface: const Color(0xFF16181B),
  inversePrimary: const Color(0xFF3E4650),
);

/// The looks to pick from in the account menu.
enum ThemeLook {
  system('Match system theme'),
  light('Light theme'),
  dark('Dark theme'),

  /// Dark greys for a dimmed control room, with colour kept for alarms,
  /// faults and other states that need someone (ISA-101).
  controlRoom('Control room theme');

  const ThemeLook(this.label);

  final String label;

  /// Whether the app draws light or dark.
  ThemeMode get mode => switch (this) {
    ThemeLook.system => ThemeMode.system,
    ThemeLook.light => ThemeMode.light,
    ThemeLook.dark || ThemeLook.controlRoom => ThemeMode.dark,
  };

  /// The theme the app uses when it draws dark.
  ThemeData darkTheme() =>
      buildTheme(Brightness.dark, controlRoom: this == ThemeLook.controlRoom);
}

/// The theme the user picked: follow the system, light, dark or the
/// control room look. Kept on this computer.
class ThemeChoice extends ValueNotifier<ThemeLook> {
  ThemeChoice([super.value = ThemeLook.system]);

  static const _key = 'ui.theme';

  static Future<ThemeChoice> load() async {
    final p = await SharedPreferences.getInstance();
    return ThemeChoice(
      ThemeLook.values.asNameMap()[p.getString(_key)] ?? ThemeLook.system,
    );
  }

  Future<void> set(ThemeLook look) async {
    value = look;
    final p = await SharedPreferences.getInstance();
    await p.setString(_key, look.name);
  }
}
