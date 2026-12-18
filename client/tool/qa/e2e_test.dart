// End-to-end check of the app against a running server, for example one
// fed by simulated cameras (server/cmd/camsim). Not part of the test suite.
//
//   flutter test tool/qa/e2e_test.dart --update-goldens \
//     --dart-define=SERVER=127.0.0.1:7443 \
//     --dart-define=USER=admin --dart-define=PASS=...
//
// It signs in through the real sign-in screen with the real API client,
// then, at desktop and phone sizes in light and dark, opens every page,
// taps every button, menu, switch and list row it finds there (skipping
// ones that delete, remove or sign out), and reports exceptions and
// layout overflows. Screenshots go to tool/qa/out/, and the report to
// tool/qa/out/report.txt. Live video is shown as camera snapshots, since
// the test cannot run the video plugins.
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/connect.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/saved.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

const _server = String.fromEnvironment(
  'SERVER',
  defaultValue: '127.0.0.1:7443',
);
const _user = String.fromEnvironment('USER', defaultValue: 'admin');
const _pass = String.fromEnvironment('PASS');

/// Buttons whose text or tooltip matches this are not pressed.
final _risky = RegExp(
  r'log ?out|sign out|delete|remove|forget|disable|turn off|clear|reset|'
  r'replace|new token|install|download|uninstall|unlock|recordings|'
  r'play from|full screen',
  caseSensitive: false,
);

final _report = StringBuffer();
final _problems = <String>[];
var _where = '';

void _note(String s) {
  _report.writeln(s);
  // ignore: avoid_print
  print(s);
}

Future<void> _loadFonts() async {
  final cache = '${Platform.environment['FLUTTER_ROOT']}/bin/cache/artifacts';
  for (final family in ['Roboto', 'FlutterTest', 'monospace']) {
    final f = FontLoader(family);
    for (final w in ['Regular', 'Medium', 'Bold', 'Light']) {
      f.addFont(
        Future.value(
          ByteData.sublistView(
            File('$cache/material_fonts/Roboto-$w.ttf').readAsBytesSync(),
          ),
        ),
      );
    }
    await f.load();
  }
  final inter = FontLoader('Inter');
  for (final w in ['Regular', 'Medium', 'SemiBold', 'Bold']) {
    inter.addFont(
      Future.value(
        ByteData.sublistView(
          File('assets/fonts/Inter-$w.ttf').readAsBytesSync(),
        ),
      ),
    );
  }
  await inter.load();
  final icons = FontLoader('MaterialIcons')
    ..addFont(
      Future.value(
        ByteData.sublistView(
          File('$cache/material_fonts/MaterialIcons-Regular.otf')
              .readAsBytesSync(),
        ),
      ),
    );
  await icons.load();
}

/// Lets real network calls finish while frames are drawn.
Future<void> _settle(WidgetTester t, {int ms = 800}) async {
  for (var i = 0; i < 4; i++) {
    await t.runAsync(
      () => Future<void>.delayed(Duration(milliseconds: ms ~/ 4)),
    );
    // Enough frames for menus and pages to finish sliding in.
    for (var f = 0; f < 6; f++) {
      await t.pump(const Duration(milliseconds: 16));
    }
  }
}

Future<void> _shot(WidgetTester t, String name) async {
  final file = name.toLowerCase().replaceAll(RegExp(r'[^a-z0-9]+'), '-');
  await expectLater(
    find.byType(MaterialApp).first,
    matchesGoldenFile('out/$file.png'),
  );
}

bool _tappable(Widget w) => switch (w) {
  ButtonStyleButton b => b.onPressed != null,
  IconButton b => b.onPressed != null,
  FloatingActionButton b => b.onPressed != null,
  ListTile l => l.onTap != null,
  InkWell i => i.onTap != null,
  Switch s => s.onChanged != null,
  Checkbox c => c.onChanged != null,
  SegmentedButton<Object?> _ => true,
  PopupMenuButton<Object?> _ => true,
  _ => false,
};

/// A name for a control: its text, tooltip or icon.
String _label(Element e) {
  final texts = <String>[];
  void walk(Element el) {
    final w = el.widget;
    if (w is Text && w.data != null) texts.add(w.data!);
    if (w is Tooltip && w.message != null) texts.add(w.message!);
    if (w is Icon && w.icon != null && texts.isEmpty) {
      texts.add('icon:${w.icon!.codePoint.toRadixString(16)}');
    }
    if (texts.length < 3) el.visitChildElements(walk);
  }

  final w = e.widget;
  if (w is IconButton && w.tooltip != null) return w.tooltip!;
  // Tooltips wrap their child, so look up a few levels too.
  var up = '';
  e.visitAncestorElements((a) {
    if (a.widget is Tooltip) {
      up = (a.widget as Tooltip).message ?? '';
      return false;
    }
    return a.depth > e.depth - 4;
  });
  walk(e);
  final s = [if (up.isNotEmpty) up, ...texts].join(' / ');
  return s.isEmpty ? w.runtimeType.toString() : s;
}

/// The controls on screen now, one per position, with their names.
List<(String, Offset)> _controls(WidgetTester t) {
  final seen = <(String, Offset)>[];
  for (final e
      in find
          .byWidgetPredicate(_tappable, skipOffstage: true)
          .hitTestable()
          .evaluate()) {
    final box = e.renderObject;
    if (box is! RenderBox || !box.hasSize) continue;
    final c = box.localToGlobal(box.size.center(Offset.zero));
    if (seen.any((s) => (s.$2 - c).distance < 3)) continue;
    seen.add((_label(e), c));
  }
  return seen;
}

Future<void> _popAll(WidgetTester t) async {
  for (var i = 0; i < 6; i++) {
    final navs = find.byType(Navigator).evaluate().toList();
    var popped = false;
    for (final n in navs) {
      final s = (n as StatefulElement).state as NavigatorState;
      if (s.canPop()) {
        s.pop();
        popped = true;
        break;
      }
    }
    if (!popped) return;
    await _settle(t, ms: 300);
  }
}

/// Taps every control on a page. [base] brings the page back before each
/// tap, since a tap can change what is shown.
Future<void> _sweep(
  WidgetTester t,
  String page,
  Future<void> Function() base,
) async {
  await base();
  final list = _controls(t);
  _note('-- $page: ${list.length} controls');
  var n = 0;
  for (final (label, at) in list) {
    if (_risky.hasMatch(label)) {
      _note('   skip  $label');
      continue;
    }
    if (n > 0) await base();
    n++;
    _where = '$page > $label';
    // Find it again: the control at the same place with the same name.
    final all = _controls(t);
    var now = all.where((c) => c.$1 == label && (c.$2 - at).distance < 6);
    if (now.isEmpty) {
      // A status in its name may have changed, or the list moved: take
      // the one control with the same first word.
      String key(String l) => l
          .split(' / ')
          .firstWhere((x) => !x.startsWith('icon:'), orElse: () => l);
      final same = all.where((c) => key(c.$1) == key(label)).toList();
      if (same.length == 1) now = same;
    }
    if (now.isEmpty) {
      _note('   gone  $label');
      continue;
    }
    try {
      await t.tapAt(now.first.$2);
      await _settle(t, ms: 600);
    } catch (e) {
      _problems.add('$_where: $e');
    }
    final ex = t.takeException();
    if (ex != null) _problems.add('$_where: $ex');
    _note('   tap   $label');
    await _popAll(t);
  }
}

void main() {
  setUpAll(() async {
    await _loadFonts();
    HttpOverrides.global = null;
    // ignore: invalid_use_of_visible_for_testing_member
    SharedPreferences.setMockInitialValues({});
  });

  tearDownAll(() async {
    _note('\n== ${_problems.length} problems');
    for (final p in _problems) {
      _note(p);
    }
    await Directory('tool/qa/out').create(recursive: true);
    await File('tool/qa/out/report.txt').writeAsString(_report.toString());
  });

  for (final (name, size, brightness) in [
    ('desktop-light', const Size(1600, 1000), Brightness.light),
    ('desktop-dark', const Size(1600, 1000), Brightness.dark),
    ('phone-dark', const Size(412, 900), Brightness.dark),
    ('phone-light', const Size(412, 900), Brightness.light),
  ]) {
    testWidgets('sweep $name', (t) async {
      final errors = <FlutterErrorDetails>[];
      final old = FlutterError.onError;
      FlutterError.onError = (d) {
        errors.add(d);
        _problems.add(
          '$name $_where: ${d.exceptionAsString().split('\n').first}',
        );
      };
      t.view.physicalSize = size;
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      _where = '$name sign in';

      // Sign in through the real screen.
      ApiClient? client;
      User? user;
      await t.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(brightness),
          home: ConnectScreen(
            saved: const SavedServer(),
            onConnected: (c, u) {
              client = c;
              user = u;
            },
          ),
        ),
      );
      await _settle(t);
      await t.enterText(find.widgetWithText(TextField, 'Server'), _server);
      await t.enterText(find.widgetWithText(TextField, 'Username'), _user);
      await t.enterText(find.widgetWithText(TextField, 'Password'), _pass);
      await _settle(t);
      await _shot(t, '$name sign-in');
      await t.tap(find.text('Log in'));
      await _settle(t, ms: 2000);
      if (find.text('They match, trust it').evaluate().isNotEmpty) {
        await _shot(t, '$name trust-certificate');
        await t.tap(find.text('They match, trust it'));
        await _settle(t, ms: 2000);
      }
      for (var i = 0; i < 10 && client == null; i++) {
        await _settle(t);
      }
      expect(client, isNotNull, reason: 'sign-in did not finish');

      // The shell, as the app builds it.
      // The client's connections belong to the test's zone, so its calls
      // are made there and given real time to finish between frames.
      Future<void> wait(Future<void> f) async {
        var done = false;
        f.whenComplete(() => done = true).ignore();
        for (var i = 0; i < 60 && !done; i++) {
          await _settle(t, ms: 400);
        }
      }

      final board = Board(client!);
      await wait(board.start());
      final ids = [for (final tl in board.tiles) tl.camera.id];
      _note('$name: ${ids.length} cameras');
      final views = Views.starter(ids);
      final snaps = <int, Uint8List>{};
      await wait(() async {
        for (final id in ids) {
          try {
            snaps[id] = await client!.snapshot(id);
          } catch (_) {}
        }
      }());
      await t.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(brightness),
          home: HomeShell(
            board: board,
            views: views,
            user: user!,
            theme: ThemeChoice(
              brightness == Brightness.dark ? ThemeLook.dark : ThemeLook.light,
            ),
            onLogout: () {},
            actions: VmsActions(
              ptz: client,
              snapshot: (c) => client!.snapshot(c.id),
              video: (context, stream, full) {
                final b = snaps[stream.cameraId];
                return b == null
                    ? const ColoredBox(color: Color(0xFF000000))
                    : Image.memory(
                        b,
                        fit: full ? BoxFit.contain : BoxFit.cover,
                        gaplessPlayback: true,
                      );
              },
            ),
            maps: client,
            bookmarks: client,
            objects: client,
            admin: client,
            onChangePassword: client!.changePassword,
            twoFactor: client,
            doors: client,
            exports: client,
          ),
        ),
      );
      await t.runAsync(() async {
        for (final b in snaps.values) {
          await precacheImage(
            MemoryImage(b),
            t.element(find.byType(HomeShell)),
          );
        }
      });
      await _settle(t, ms: 1500);

      final pages = [
        'Live',
        'Focus',
        'Alarms',
        'Incidents',
        'Search',
        'Doors',
        'Maps',
      ];
      // The pages are listed only in the Menu (since v0.26): open it,
      // then pick the page there.
      Future<void> open(String page) async {
        await _popAll(t);
        var m = find.text('Menu').hitTestable();
        if (m.evaluate().isEmpty) m = find.byTooltip('Menu').hitTestable();
        if (m.evaluate().isEmpty) {
          _problems.add('$_where: no Menu button to open $page');
          return;
        }
        await t.tap(m.first);
        await _settle(t, ms: 800);
        final f = find.text(page).hitTestable();
        if (f.evaluate().isEmpty) {
          _problems.add('$_where: the Menu has no $page');
          await _popAll(t);
          return;
        }
        await t.tap(f.last);
        await _settle(t);
      }

      for (final page in pages) {
        _where = '$name $page';
        await open(page);
        await _settle(t, ms: 1200);
        await _shot(t, '$name $page');
        await _sweep(t, '$name $page', () => open(page));
      }

      // Menus, the camera page and, for admins, every settings tab.
      Future<void> menu(String tooltip) async {
        await open('Live');
        final f = find.byTooltip(tooltip).hitTestable();
        if (f.evaluate().isEmpty) return;
        await t.tap(f.first);
        await _settle(t, ms: 1500);
      }

      final first = board.tiles.first.camera.name;
      final extra = <(String, Future<void> Function())>[
        ('account menu', () => menu('Account and settings')),
        ('tile menu', () => menu('Tile options for $first')),
        (
          'camera page',
          () async {
            await menu('Tile options for $first');
            await t.tap(find.text('Open full size').last);
            await _settle(t, ms: 1500);
          },
        ),
        if (user!.isAdmin)
          for (final tab in [
            'System',
            'Users',
            'Rules',
            'Integrations',
            'Webhooks',
            'Logs',
          ])
            (
              'settings $tab',
              () async {
                await open('Live');
                final rail = find.byTooltip('Server settings').hitTestable();
                if (rail.evaluate().isNotEmpty) {
                  await t.tap(rail.first);
                } else {
                  await t.tap(find.byTooltip('Account and settings'));
                  await _settle(t, ms: 800);
                  await t.tap(find.text('Server settings').last);
                }
                await _settle(t, ms: 1500);
                await t.tap(find.text(tab).last);
                await _settle(t, ms: 1500);
              },
            ),
      ];
      for (final (page, base) in extra) {
        _where = '$name $page';
        try {
          await base();
          await _shot(t, '$name $page');
          await _sweep(t, '$name $page', base);
        } catch (e) {
          _problems.add('$name $page: could not open: $e');
        }
      }

      final pagesAfter = find.byType(Scaffold).evaluate().length;
      _note('scaffolds after sweep: $pagesAfter');
      await t.pumpWidget(const SizedBox());
      board.dispose();
      await _settle(t);
      await t.pump(const Duration(minutes: 2));
      FlutterError.onError = old;
      _note('$name: ${errors.length} framework errors');
    });
  }
}
