import 'package:amax_vms/screens/live.dart';
import 'package:amax_vms/state/camera_list_width.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/splitter.dart';
import 'package:flutter/gestures.dart'
    show PointerDeviceKind, kDoubleTapMinTime;
import 'package:flutter/rendering.dart' show RendererBinding;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'accessibility_test.dart' show pumpPage;
import 'live_tiles_test.dart' show pumpLive;

const _key = 'live.camera_list_width';

Finder get _splitter => find.byType(PaneSplitter);
Finder get _strip => find.byType(FoldedPaneStrip);

/// How wide the camera list is on screen.
double listWidth(WidgetTester tester) =>
    tester.getSize(find.byType(CameraList)).width;

/// What this device has kept.
Future<double?> saved() async =>
    (await SharedPreferences.getInstance()).getDouble(_key);

/// Puts the keyboard on the splitter.
void focusSplitter(WidgetTester tester) {
  final at = find.descendant(of: _splitter, matching: find.byType(MouseRegion));
  Focus.of(tester.element(at.first)).requestFocus();
}

/// Whether the keyboard is on [target] or inside it.
bool hasFocus(WidgetTester tester, Finder target) {
  final at = FocusManager.instance.primaryFocus?.context;
  if (at == null) return false;
  final inside = find.descendant(
    of: target,
    matching: find.byWidgetPredicate((_) => true),
  );
  return [
    ...target.evaluate(),
    ...inside.evaluate(),
  ].any((e) => identical(e, at));
}

void main() {
  setUp(() {
    SharedPreferences.setMockInitialValues({});
    cameraListWidth.value = CameraListWidth.standard;
  });

  test('the widest is 480 px or 40% of the window, never under 200', () {
    expect(CameraListWidth.widest(2000), 480);
    expect(CameraListWidth.widest(1000), 400);
    expect(CameraListWidth.widest(400), 200);
    expect(CameraListWidth.fit(100, 1400), 200);
    expect(CameraListWidth.fit(600, 1400), 480);
    expect(CameraListWidth.fit(600, 1000), 400);
    expect(CameraListWidth.fit(300, 1000), 300);
  });

  test('a saved width is read back, kept within bounds', () async {
    SharedPreferences.setMockInitialValues({_key: 320.0});
    final w = CameraListWidth();
    await w.load();
    expect(w.value, 320);
    SharedPreferences.setMockInitialValues({_key: 9000.0});
    await w.load();
    expect(w.value, CameraListWidth.most);
    SharedPreferences.setMockInitialValues({});
    await w.load();
    expect(w.value, CameraListWidth.standard);
  });

  testWidgets('dragging the splitter changes the width, and it is kept', (
    tester,
  ) async {
    await pumpLive(tester);
    expect(listWidth(tester), 256);
    expect(tester.getSize(_splitter).width, 8);

    await tester.drag(_splitter, const Offset(64, 0));
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 320);
    expect(await saved(), 320);

    // Never narrower than 200 px.
    await tester.drag(_splitter, const Offset(-400, 0));
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 200);

    // Never wider than 480 px (the window is 1400 px, so 40% is 560).
    await tester.drag(_splitter, const Offset(600, 0));
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 480);
    expect(await saved(), 480);
  });

  testWidgets('in a smaller window the list is at most 40% of it', (
    tester,
  ) async {
    cameraListWidth.value = 480;
    await pumpLive(tester, size: const Size(1000, 800));
    expect(listWidth(tester), 400);
    // The setting itself is left as it was, for a wider window later.
    expect(cameraListWidth.value, 480);
    // The view bar is short of room, so the Live / Recordings switch keeps
    // its icons, each named in a tooltip, and nothing overflows.
    final modes = find.byType(SegmentedButton<bool>).first;
    for (final name in ['Live', 'Recordings']) {
      expect(
        find.descendant(of: modes, matching: find.byTooltip(name)),
        findsOneWidget,
      );
      expect(
        find.descendant(of: modes, matching: find.text(name)),
        findsNothing,
      );
    }
    expect(tester.takeException(), isNull);
  });

  // A laptop's window, and the widest where the event monitor stays shut.
  for (final width in [1280.0, 1319.0]) {
    testWidgets('with 200% text a 480 px list leaves the view bar room '
        'in a ${width.round()} px window', (tester) async {
      cameraListWidth.value = 480;
      // An overflow fails the test on its own.
      await pumpPage(tester, 'Live', size: Size(width, 800), scale: 2);
      expect(listWidth(tester), 480);
      expect(tester.takeException(), isNull);
    });
  }

  testWidgets('with 200% text a short view bar keeps only the icons', (
    tester,
  ) async {
    cameraListWidth.value = 480;
    await pumpPage(tester, 'Live', size: const Size(1280, 800), scale: 2);
    // The bar is 776 px wide: room for the words at the usual text size,
    // not at twice it. Each icon is named in a tooltip.
    final modes = find.byType(SegmentedButton<bool>).first;
    for (final name in ['Live', 'Recordings']) {
      expect(
        find.descendant(of: modes, matching: find.byTooltip(name)),
        findsOneWidget,
      );
      expect(
        find.descendant(of: modes, matching: find.text(name)),
        findsNothing,
      );
    }
  });

  testWidgets('with 200% text and the usual list the switch keeps its words '
      'where they fit', (tester) async {
    await pumpPage(tester, 'Live', size: const Size(1500, 1000), scale: 2);
    final modes = find.byType(SegmentedButton<bool>).first;
    expect(
      find.descendant(of: modes, matching: find.text('Recordings')),
      findsOneWidget,
    );
  });

  testWidgets('a width kept on this device opens at that width', (
    tester,
  ) async {
    SharedPreferences.setMockInitialValues({_key: 352.0});
    await cameraListWidth.load();
    await pumpLive(tester);
    expect(listWidth(tester), 352);
  });

  testWidgets('arrow keys move it 16 px; Home and End go to either end', (
    tester,
  ) async {
    await pumpLive(tester);
    focusSplitter(tester);
    await tester.pump();

    await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 272);
    expect(await saved(), 272);
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 240);
    await tester.sendKeyEvent(LogicalKeyboardKey.end);
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 480);
    await tester.sendKeyEvent(LogicalKeyboardKey.home);
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 200);
    expect(await saved(), 200);
  });

  testWidgets('a double-click puts it back to 256 px', (tester) async {
    cameraListWidth.value = 400;
    await pumpLive(tester);
    expect(listWidth(tester), 400);
    await tester.tap(_splitter);
    await tester.pump(kDoubleTapMinTime);
    await tester.tap(_splitter);
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 256);
    expect(await saved(), 256);
  });

  testWidgets('screen readers hear a slider with its width in pixels', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpLive(tester);
    expect(
      tester.getSemantics(_splitter),
      isSemantics(
        isSlider: true,
        label: 'Camera list width',
        value: '256 pixels',
        increasedValue: '272 pixels',
        decreasedValue: '240 pixels',
        hasIncreaseAction: true,
        hasDecreaseAction: true,
        isFocusable: true,
      ),
    );
    // The tooltip is for the mouse; it isn't read out as well.
    expect(
      find.bySemanticsLabel('Drag to resize the camera list'),
      findsNothing,
    );
    tester.semantics.increase(find.semantics.byLabel('Camera list width'));
    await tester.pumpAndSettle(listRest);
    expect(listWidth(tester), 272);
    expect(tester.getSemantics(_splitter), isSemantics(value: '272 pixels'));
    handle.dispose();
  });

  testWidgets('the splitter shows a resize pointer and says what it does', (
    tester,
  ) async {
    await pumpLive(tester);
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    await mouse.moveTo(tester.getCenter(_splitter));
    await tester.pump();
    expect(
      RendererBinding.instance.mouseTracker.debugDeviceActiveCursor(1),
      SystemMouseCursors.resizeColumn,
    );
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Drag to resize the camera list'), findsOneWidget);
    await mouse.moveTo(Offset.zero);
    await tester.pumpAndSettle();
  });

  testWidgets('hidden, a strip stays at the edge to show the list again', (
    tester,
  ) async {
    cameraListWidth.value = 320;
    await pumpLive(tester);
    expect(_strip, findsNothing);

    await tester.tap(find.byTooltip('Hide camera list'));
    await tester.pumpAndSettle();
    expect(find.byType(CameraList), findsNothing);
    expect(_splitter, findsNothing);
    expect(_strip, findsOneWidget);
    expect(tester.getSize(_strip).width, FoldedPaneStrip.width);
    expect(tester.getTopLeft(_strip).dx, 0);
    expect(
      find.descendant(of: _strip, matching: find.text('Cameras')),
      findsOneWidget,
    );
    // "Cameras" is written upwards.
    expect(
      tester
          .widget<RotatedBox>(
            find.ancestor(
              of: find.text('Cameras'),
              matching: find.byType(RotatedBox),
            ),
          )
          .quarterTurns,
      3,
    );
    // Only the strip offers to show it, so there is one such button.
    expect(find.byTooltip('Show camera list'), findsOneWidget);

    await tester.tap(_strip);
    await tester.pumpAndSettle();
    expect(_strip, findsNothing);
    // It comes back at the width it had.
    expect(listWidth(tester), 320);
  });

  testWidgets('hidden and shown from the keyboard, the focus moves across', (
    tester,
  ) async {
    await pumpLive(tester);
    final hide = find.widgetWithIcon(IconButton, Icons.chevron_left);
    expect(find.byTooltip('Hide camera list'), findsOneWidget);
    Focus.of(
      tester.element(
        find.descendant(of: hide, matching: find.byIcon(Icons.chevron_left)),
      ),
    ).requestFocus();
    await tester.pump();
    expect(hasFocus(tester, hide), isTrue);

    // Hiding the list takes the button away: the strip that replaces it
    // has the keyboard, not the top of the page.
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(find.byType(CameraList), findsNothing);
    expect(hasFocus(tester, _strip), isTrue);

    // And back: the strip goes, and the Hide camera list button has it.
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(_strip, findsNothing);
    expect(find.byType(CameraList), findsOneWidget);
    expect(hasFocus(tester, hide), isTrue);

    // With the space bar too.
    await tester.sendKeyEvent(LogicalKeyboardKey.space);
    await tester.pumpAndSettle();
    expect(hasFocus(tester, _strip), isTrue);
  });

  testWidgets('hidden with the mouse, the strip does not take the keyboard', (
    tester,
  ) async {
    await pumpLive(tester);
    await tester.tap(find.byTooltip('Hide camera list'));
    await tester.pumpAndSettle();
    expect(_strip, findsOneWidget);
    expect(hasFocus(tester, _strip), isFalse);
  });

  testWidgets('screen readers hear the strip as a Show camera list button', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpLive(tester);
    await tester.tap(find.byTooltip('Hide camera list'));
    await tester.pumpAndSettle();
    expect(
      tester.getSemantics(_strip),
      isSemantics(
        isButton: true,
        label: 'Show camera list',
        hasTapAction: true,
      ),
    );
    handle.dispose();
  });

  testWidgets('with large text the strip widens so the word still fits', (
    tester,
  ) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await pumpLive(tester);
    await tester.tap(find.byTooltip('Hide camera list'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(
      tester.getSize(_strip).width,
      greaterThanOrEqualTo(FoldedPaneStrip.width),
    );
    final word = tester.getSize(find.text('Cameras'));
    // Turned upwards, the word's height runs across the strip.
    expect(tester.getSize(_strip).width, greaterThan(word.height));
  });

  testWidgets('tiles keep their stream until the pointer rests for 1 s', (
    tester,
  ) async {
    // Wide enough that a quarter tile plays the best stream once the list
    // is narrow, but the small one while it is wide.
    cameraListWidth.value = 480;
    await pumpLive(
      tester,
      view: CameraView(name: 'View 1', cells: [1, null, null, null]),
      size: const Size(3150, 1500),
    );
    expect(find.text('full:cam1_lo'), findsOneWidget);

    final drag = await tester.startGesture(tester.getCenter(_splitter));
    await drag.moveBy(const Offset(-140, 0));
    await tester.pump();
    await drag.moveBy(const Offset(-140, 0));
    await tester.pump();
    expect(listWidth(tester), 200);
    // The tile has grown, but plays on with the stream it had.
    expect(find.text('full:cam1_lo'), findsOneWidget);
    expect(find.text('full:cam1_hi'), findsNothing);

    // Still held down, still moving a little: still the same stream.
    await tester.pump(const Duration(milliseconds: 600));
    await drag.moveBy(const Offset(4, 0));
    await tester.pump(const Duration(milliseconds: 600));
    expect(find.text('full:cam1_hi'), findsNothing);

    // At rest for a second, the tile picks the stream for its size.
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('full:cam1_hi'), findsOneWidget);
    await drag.up();
    await tester.pumpAndSettle();
    // The small stream plays on over it while the best one connects.
    await tester.pump(streamHandOver);
    expect(find.text('full:cam1_lo'), findsNothing);
  });
}
