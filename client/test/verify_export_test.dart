import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/verify_export.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeExports implements ExportSource {
  final asked = <String>[];

  @override
  Future<List<ExportRecord>> verifyExport(String sha256) async {
    asked.add(sha256);
    if (sha256 != 'aa') return const [];
    return [
      ExportRecord(
        cameraName: 'Gate',
        start: DateTime.utc(2026, 12, 10, 9),
        end: DateTime.utc(2026, 12, 10, 9, 1, 30),
        by: 'op',
        at: DateTime.utc(2026, 12, 10, 10),
        bytes: 25 * 1048576,
      ),
    ];
  }
}

void main() {
  testWidgets('a file is checked by its fingerprint', (tester) async {
    final f = FakeExports();
    var next = ('Gate.mp4', 'aa');
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: VerifyExportDialog(source: f, hasher: () async => next),
        ),
      ),
    );
    await tester.tap(find.text('Choose file'));
    await tester.pumpAndSettle();
    expect(find.text('SHA-256 aa'), findsOneWidget);
    expect(find.textContaining('Unchanged.'), findsOneWidget);
    expect(find.textContaining('Gate, '), findsOneWidget);
    expect(find.textContaining('Exported by op'), findsOneWidget);

    next = ('Gate edited.mp4', 'bb');
    await tester.tap(find.text('Choose another file'));
    await tester.pumpAndSettle();
    expect(find.textContaining('No match.'), findsOneWidget);
    expect(find.textContaining('Unchanged.'), findsNothing);
    expect(f.asked, ['aa', 'bb']);
  });
}
