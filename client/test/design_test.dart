import 'dart:math' as math;

import 'package:amax_vms/screens/day_timeline.dart' show playheadColours;
import 'package:amax_vms/ui/priority.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Checks every colour that carries a meaning against the backgrounds it
/// is really drawn on, so a palette change can't quietly drop below WCAG
/// AA: 4.5:1 for words, 3:1 for icons, outlines and other parts.
void main() {
  const words = 4.5, parts = 3.0;

  final looks = {
    'light': buildTheme(Brightness.light),
    'dark': buildTheme(Brightness.dark),
    'control room': buildTheme(Brightness.dark, controlRoom: true),
  };

  /// How different two colours look: the distance between them in CIE
  /// L*a*b* (CIE76), where about 2 is just noticeable and over 30 is
  /// clearly another colour.
  double colourDifference(Color a, Color b) {
    List<double> lab(Color c) {
      double lin(double v) => v <= 0.04045
          ? v / 12.92
          : math.pow((v + 0.055) / 1.055, 2.4).toDouble();
      final r = lin(c.r), g = lin(c.g), bl = lin(c.b);
      final x = (0.4124 * r + 0.3576 * g + 0.1805 * bl) / 0.95047;
      final y = 0.2126 * r + 0.7152 * g + 0.0722 * bl;
      final z = (0.0193 * r + 0.1192 * g + 0.9505 * bl) / 1.08883;
      double f(double t) =>
          t > 0.008856 ? math.pow(t, 1 / 3).toDouble() : 7.787 * t + 16 / 116;
      return [116 * f(y) - 16, 500 * (f(x) - f(y)), 200 * (f(y) - f(z))];
    }

    final p = lab(a), q = lab(b);
    return math.sqrt(
      math.pow(p[0] - q[0], 2) +
          math.pow(p[1] - q[1], 2) +
          math.pow(p[2] - q[2], 2),
    );
  }

  void atLeast(Color fg, Color bg, double ratio, String what) {
    expect(
      contrastRatio(fg, bg),
      greaterThanOrEqualTo(ratio),
      reason:
          '$what: ${contrastRatio(fg, bg).toStringAsFixed(2)}:1, '
          'needs $ratio:1',
    );
  }

  for (final MapEntry(key: name, value: theme) in looks.entries) {
    group('the $name theme', () {
      final scheme = theme.colorScheme;
      final states = theme.extension<StateColors>()!;
      final priorities = theme.extension<PriorityColors>()!;
      // Pages, cards, list rows and fields; the highest container only
      // carries icons and borders.
      final surfaces = {
        'page': scheme.surface,
        'field': scheme.surfaceContainerLowest,
        'card': scheme.surfaceContainerLow,
        'panel': scheme.surfaceContainer,
        'hovered row': scheme.surfaceContainerHigh,
        // On glass, pages are the backdrop's gradient under its glows,
        // so words and outlines sit on its darkest corners too, bare or
        // under a see-through pane.
        if (theme.extension<GlassLook>() case final g?) ...{
          'glass page, top left': Color.alphaBlend(g.glow, g.base),
          'glass page, bottom right': Color.alphaBlend(g.glowEnd, g.baseEnd),
          'glass pane, top left': Color.alphaBlend(
            g.panel,
            Color.alphaBlend(g.glow, g.base),
          ),
        },
      };
      final stateColours = {
        'alarm': states.alarm,
        'motion': states.motion,
        'offline': states.offline,
        'normal': states.normal,
        'recording': states.recording,
        'fault': states.fault,
      };

      test('body text, secondary text, links and errors read', () {
        for (final MapEntry(key: where, value: bg) in surfaces.entries) {
          atLeast(scheme.onSurface, bg, words, 'text on the $where');
          atLeast(scheme.onSurfaceVariant, bg, words, 'quiet text, $where');
          atLeast(scheme.primary, bg, words, 'text buttons on the $where');
          atLeast(scheme.error, bg, words, 'errors on the $where');
        }
        atLeast(scheme.onPrimary, scheme.primary, words, 'filled buttons');
      });

      test('field borders and outlines stand out from the page', () {
        for (final MapEntry(key: where, value: bg) in surfaces.entries) {
          if (where == 'hovered row') continue;
          atLeast(scheme.outline, bg, parts, 'outline, $where');
        }
      });

      test('state colours read as words, on their tint and as icons', () {
        for (final MapEntry(key: state, value: c) in stateColours.entries) {
          for (final MapEntry(key: where, value: bg) in surfaces.entries) {
            atLeast(c, bg, words, '$state words on the $where');
          }
          for (final where in ['page', 'field', 'card', 'panel']) {
            final pill = Color.alphaBlend(statusTint(c), surfaces[where]!);
            atLeast(c, pill, words, '$state words on its pill, $where');
          }
          atLeast(
            c,
            scheme.surfaceContainerHighest,
            parts,
            '$state icon on the highest container',
          );
        }
        for (final where in ['page', 'card']) {
          atLeast(states.selected, surfaces[where]!, parts, 'selection');
        }
      });

      test('timeline colours show on the track and differ from each other', () {
        // The bar's grey track means not recorded; everything drawn on
        // it, and the outline of activity with no recording, shows.
        final track = scheme.surfaceContainerHighest;
        final timeline = {
          'recorded video': states.recordedVideo,
          'motion': states.motionVideo,
          'person': states.personVideo,
          'vehicle': states.vehicleVideo,
          'other analytics': states.analyticsVideo,
        };
        for (final MapEntry(key: what, value: c) in timeline.entries) {
          atLeast(c, track, parts, '$what on the timeline track');
          for (final where in ['page', 'card']) {
            atLeast(c, surfaces[where]!, parts, '$what swatch, $where');
          }
        }
        // Alarm markers sit under the bar, on the page.
        atLeast(states.alarm, surfaces['page']!, parts, 'alarm marker');
        // The playhead is a line edged each side: over everything the bar
        // draws, the line or its edges stand out, and the line stands out
        // from its edges and, above the bar, from the page.
        final head = playheadColours(scheme);
        atLeast(head.line, head.edge, parts, 'playhead line on its edges');
        atLeast(head.line, surfaces['page']!, parts, 'playhead on the page');
        for (final MapEntry(key: what, value: c) in {
          'the track': track,
          ...timeline,
        }.entries) {
          final best = math.max(
            contrastRatio(head.line, c),
            contrastRatio(head.edge, c),
          );
          expect(
            best,
            greaterThanOrEqualTo(parts),
            reason:
                'playhead over $what: ${best.toStringAsFixed(2)}:1, '
                'needs $parts:1',
          );
        }
        final names = timeline.keys.toList();
        for (var i = 0; i < names.length; i++) {
          for (var j = i + 1; j < names.length; j++) {
            final d = colourDifference(
              timeline[names[i]]!,
              timeline[names[j]]!,
            );
            expect(
              d,
              greaterThanOrEqualTo(30),
              reason:
                  '${names[i]} and ${names[j]} look too alike: '
                  '${d.toStringAsFixed(1)}',
            );
          }
        }
      });

      test('priority badges read and outlines show', () {
        for (final p in [1, 2, 3, 4]) {
          final c = priorities.of(p);
          final label = priorityLabel(p);
          if (priorityFilled(p)) {
            atLeast(readableOn(c), c, words, '$label words on its badge');
          }
          for (final MapEntry(key: where, value: bg) in surfaces.entries) {
            atLeast(c, bg, parts, '$label edge or icon on the $where');
            if (!priorityFilled(p)) {
              atLeast(c, bg, words, '$label words on the $where');
            }
          }
        }
        expect(priorities.critical, states.alarm);
        expect(priorities.high, states.fault);
      });

      test('the side menu and tooltips read', () {
        final rail = theme.navigationRailTheme;
        final bg = rail.backgroundColor!;
        atLeast(rail.selectedLabelTextStyle!.color!, bg, words, 'menu item');
        atLeast(rail.unselectedLabelTextStyle!.color!, bg, words, 'menu');
        final tip = theme.tooltipTheme;
        final tipBg = (tip.decoration! as BoxDecoration).color!;
        atLeast(
          tip.textStyle!.color!,
          Color.alphaBlend(tipBg, scheme.surface),
          words,
          'tooltip',
        );
      });
    });
  }

  group('over video', () {
    // The darkest picture, and the brightest picture under the scrim
    // along a tile's top edge.
    const black = Color(0xFF000000);
    final scrimmed = Color.alphaBlend(VideoColors.scrim, Colors.white);
    final shaded = Color.alphaBlend(VideoColors.shade, Colors.white);

    test('words read on the scrim, the shade and panels', () {
      for (final (bg, where) in [
        (scrimmed, 'scrim'),
        (shaded, 'shade'),
        (VideoColors.panel, 'panel'),
        (VideoColors.backdrop, 'backdrop'),
      ]) {
        atLeast(VideoColors.text, bg, words, 'words on the $where');
      }
      atLeast(VideoColors.error, VideoColors.panel, words, 'PTZ errors');
      atLeast(VideoColors.error, scrimmed, words, 'errors on the scrim');
    });

    test('state icons, marks and boxes show on dark and scrimmed video', () {
      const v = StateColors.video;
      for (final (c, what) in [
        (v.alarm, 'alarm'),
        (v.motion, 'motion'),
        (v.offline, 'offline'),
        (v.fault, 'fault'),
        (VideoColors.on, 'a control that is on'),
        (VideoColors.armed, 'the armed bell'),
        (VideoColors.person, 'a person box'),
        (VideoColors.vehicle, 'a vehicle box'),
        (VideoColors.motion, 'a motion box'),
        (VideoColors.other, 'another box'),
      ]) {
        atLeast(c, black, parts, '$what on black');
        atLeast(c, scrimmed, parts, '$what on the scrim');
      }
      // A selected tile's edge and the PTZ marks lie on the picture
      // itself, dark or light.
      for (final (c, what) in [
        (StateColors.light.selected, 'selected edge'),
        (StateColors.dark.selected, 'selected edge'),
        (VideoColors.mark, 'a mark'),
      ]) {
        atLeast(c, black, parts, '$what on black');
        atLeast(c, Colors.white, parts, '$what on white');
      }
    });
  });

  group('the control room theme', () {
    final theme = looks['control room']!;
    final scheme = theme.colorScheme;
    final states = theme.extension<StateColors>()!;
    double saturation(Color c) => HSLColor.fromColor(c).saturation;

    test('is dark, with low-luminance grey surfaces', () {
      expect(theme.brightness, Brightness.dark);
      for (final c in [
        scheme.surface,
        scheme.surfaceContainerLowest,
        scheme.surfaceContainerLow,
        scheme.surfaceContainer,
        scheme.surfaceContainerHigh,
        scheme.surfaceContainerHighest,
        theme.navigationRailTheme.backgroundColor!,
      ]) {
        expect(c.computeLuminance(), lessThan(0.04));
        expect(saturation(c), lessThan(0.15), reason: 'grey, not tinted');
      }
      // Soft off-white words, not glaring white.
      expect(scheme.onSurface.computeLuminance(), lessThan(0.7));
    });

    test('keeps colour for states that need someone', () {
      for (final c in [
        scheme.primary,
        scheme.secondary,
        scheme.tertiary,
        states.normal,
        states.recording,
        states.selected,
      ]) {
        expect(saturation(c), lessThan(0.2), reason: 'normal is grey');
      }
      for (final c in [states.alarm, states.fault, states.offline]) {
        expect(saturation(c), greaterThan(0.3), reason: 'abnormal is colour');
      }
    });
  });

  group('the theme choice', () {
    test('keeps the control room look between runs', () async {
      SharedPreferences.setMockInitialValues({});
      final choice = await ThemeChoice.load();
      expect(choice.value, ThemeLook.system);
      await choice.set(ThemeLook.controlRoom);
      final again = await ThemeChoice.load();
      expect(again.value, ThemeLook.controlRoom);
      expect(again.value.mode, ThemeMode.dark);
      expect(
        again.value.darkTheme().extension<StateColors>(),
        StateColors.controlRoom,
      );
      expect(
        ThemeLook.dark.darkTheme().extension<StateColors>(),
        StateColors.dark,
      );
    });

    test('reads the light and dark choices saved before', () async {
      for (final (saved, look) in [
        ('light', ThemeLook.light),
        ('dark', ThemeLook.dark),
        ('system', ThemeLook.system),
        ('something else', ThemeLook.system),
      ]) {
        SharedPreferences.setMockInitialValues({'ui.theme': saved});
        expect((await ThemeChoice.load()).value, look);
      }
    });
  });
}
