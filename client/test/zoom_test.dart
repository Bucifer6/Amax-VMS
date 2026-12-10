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
}
