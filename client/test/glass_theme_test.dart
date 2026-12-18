import 'package:amax_vms/ui/brand.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  test('light and dark have glass; the control room stays flat', () {
    expect(buildTheme(Brightness.light).extension<GlassLook>(), isNotNull);
    expect(buildTheme(Brightness.dark).extension<GlassLook>(), isNotNull);
    final room = buildTheme(Brightness.dark, controlRoom: true);
    expect(room.extension<GlassLook>(), isNull);
    expect(room.scaffoldBackgroundColor, room.colorScheme.surface);
  });

  testWidgets('every page brings its own backdrop and nothing blurs', (
    tester,
  ) async {
    final nav = GlobalKey<NavigatorState>();
    await tester.pumpWidget(
      MaterialApp(
        navigatorKey: nav,
        theme: buildTheme(Brightness.light),
        home: const Scaffold(body: Text('first')),
      ),
    );
    expect(find.byType(GlassBackdrop), findsOneWidget);
    nav.currentState!.push(
      MaterialPageRoute<void>(
        builder: (_) => const Scaffold(body: Text('second')),
      ),
    );
    await tester.pumpAndSettle();
    // The page on top has a backdrop of its own under its see-through
    // Scaffold, so the page behind never shows through it.
    expect(
      find.ancestor(
        of: find.text('second'),
        matching: find.byType(GlassBackdrop),
      ),
      findsOneWidget,
    );
    // Live blur would make the graphics card redraw behind every panel.
    expect(find.byType(BackdropFilter), findsNothing);
  });

  testWidgets('the logo shows the app name and fits a narrow space', (
    tester,
  ) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: const Center(
          child: SizedBox(width: 120, child: AppLogo(height: 56)),
        ),
      ),
    );
    expect(find.text(AppBrand.name), findsOneWidget);
    expect(find.bySemanticsLabel(AppBrand.name), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
