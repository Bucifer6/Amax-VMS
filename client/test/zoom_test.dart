import 'package:amax_vms/ui/zoom.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  testWidgets('buttons zoom in and out, and the level resets the zoom', (
    tester,
  ) async {
    await tester.pumpWidget(
      const MaterialApp(
        home: Scaffold(
          body: ZoomableVideo(
            maxScale: 4,
            child: ColoredBox(color: Colors.green, child: Text('picture')),
          ),
        ),
      ),
    );
    IconButton button(String tip) => tester.widget<IconButton>(
      find.ancestor(of: find.byTooltip(tip), matching: find.byType(IconButton)),
    );
    expect(button('Zoom out').onPressed, isNull);
    expect(find.textContaining('×'), findsNothing);

    await tester.tap(find.byTooltip('Zoom in'));
    await tester.pump();
    expect(find.text('1.5×'), findsOneWidget);
    await tester.tap(find.byTooltip('Zoom in'));
    await tester.tap(find.byTooltip('Zoom in'));
    await tester.tap(find.byTooltip('Zoom in'));
    await tester.pump();
    // Never past the most allowed.
    expect(find.text('4.0×'), findsOneWidget);
    expect(button('Zoom in').onPressed, isNull);

    await tester.tap(find.byTooltip('Zoom out'));
    await tester.pump();
    expect(find.text('2.7×'), findsOneWidget);

    await tester.tap(find.text('2.7×'));
    await tester.pump();
    expect(find.textContaining('×'), findsNothing);
    expect(button('Zoom out').onPressed, isNull);
  });

  testWidgets('a kept zoom comes back after leaving, per tile', (tester) async {
    addTearDown(ZoomableVideo.forgetAll);
    Widget page({required bool shown}) => MaterialApp(
      home: Scaffold(
        body: shown
            ? const Row(
                children: [
                  Expanded(
                    child: ZoomableVideo(
                      memoryKey: ('tile', 0),
                      child: Text('left'),
                    ),
                  ),
                  Expanded(
                    child: ZoomableVideo(
                      memoryKey: ('tile', 1),
                      child: Text('right'),
                    ),
                  ),
                ],
              )
            : const Text('another page'),
      ),
    );
    await tester.pumpWidget(page(shown: true));
    // Zoom the first tile only, as with one camera on two tiles.
    await tester.tap(find.byTooltip('Zoom in').first);
    await tester.tap(find.byTooltip('Zoom in').first);
    await tester.pump();
    expect(find.text('2.3×'), findsOneWidget);
    // Drag the picture to look at another part of it.
    await tester.drag(find.text('left'), const Offset(-60, -40));
    await tester.pumpAndSettle();
    Matrix4 matrix() => tester
        .widget<InteractiveViewer>(find.byType(InteractiveViewer).first)
        .transformationController!
        .value;
    final before = matrix().getTranslation();

    await tester.pumpWidget(page(shown: false));
    await tester.pumpWidget(page(shown: true));
    await tester.pump();
    // Still zoomed on the first tile, and the second still is not.
    expect(find.text('2.3×'), findsOneWidget);
    expect(find.textContaining('×'), findsOneWidget);
    // And on the same part of the picture.
    final after = matrix().getTranslation();
    expect(after.x, moreOrLessEquals(before.x, epsilon: 0.5));
    expect(after.y, moreOrLessEquals(before.y, epsilon: 0.5));
    expect(before.x, isNot(moreOrLessEquals(0)));

    // Resetting forgets it.
    await tester.tap(find.text('2.3×'));
    await tester.pump();
    await tester.pumpWidget(page(shown: false));
    await tester.pumpWidget(page(shown: true));
    expect(find.textContaining('×'), findsNothing);
  });
}
