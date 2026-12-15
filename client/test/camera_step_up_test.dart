import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_settings.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/screens/recording_templates.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'setup_test.dart' show FakeSetup;

// Servers after 0.19.0 want the admin's password again (and the code
// with two-factor sign-in) before a camera or recording schedule change
// that keeps less video, or removing a camera. They answer 403 with
// password_required; the app asks, and sends the change again with it.
// The calls themselves are in camera_step_up_api_test.dart.

/// What the server says when it wants the password again.
const _ask = PasswordRequired(403, 'enter your password to keep less video');

void main() {
  group('pages', () {
    Future<Board> board() async {
      final b = Board(FakeSource());
      await b.refresh();
      return b;
    }

    Future<void> confirm(WidgetTester tester) async {
      expect(find.text('Confirm it’s you'), findsOneWidget);
      expect(find.text('Enter your password to keep less video.'), findsOne);
      await tester.enterText(
        find.byKey(const ValueKey('identity-password')),
        'right',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
    }

    testWidgets('saving camera settings asks for the password', (tester) async {
      tester.view.physicalSize = const Size(1300, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final b = await board();
      final tries = <String>[];
      await tester.pumpWidget(
        MaterialApp(
          home: CameraSettingsPage(
            board: b,
            cameraId: 1,
            initialTab: CameraSettingsTab.recording,
            actions: VmsActions(
              editCamera: (cam, e, {password = '', code = ''}) async {
                tries.add(password.isEmpty ? '-' : password);
                if (password != 'right') throw _ask;
              },
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Record'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save changes'));
      // The button spins while the password is asked for.
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      await confirm(tester);
      expect(tries, ['-', 'right']);
      expect(find.text('Camera settings saved.'), findsOneWidget);
      expect(find.text('Saved'), findsOneWidget);
    });

    testWidgets('cancelling the password saves nothing and says nothing', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1300, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final b = await board();
      await tester.pumpWidget(
        MaterialApp(
          home: CameraSettingsPage(
            board: b,
            cameraId: 1,
            initialTab: CameraSettingsTab.recording,
            actions: VmsActions(
              editCamera: (cam, e, {password = '', code = ''}) async =>
                  throw _ask,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Record'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save changes'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(find.textContaining('Could not save'), findsNothing);
      expect(find.text('Camera settings saved.'), findsNothing);
      // Still unsaved.
      expect(find.text('Save changes'), findsOneWidget);
    });

    testWidgets('removing a camera asks for the password', (tester) async {
      final b = await board();
      final tries = <String>[];
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () => Navigator.of(context).push(
                MaterialPageRoute<void>(
                  builder: (_) => CameraPage(
                    board: b,
                    user: const User(id: 1, username: 'admin', role: 'admin'),
                    cameraId: 1,
                    actions: VmsActions(
                      removeCamera: (cam, {password = '', code = ''}) async {
                        tries.add(password.isEmpty ? '-' : password);
                        if (password != 'right') throw _ask;
                      },
                    ),
                  ),
                ),
              ),
              child: const Text('open'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('More'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Remove camera').last);
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, 'Remove camera'));
      await tester.pumpAndSettle();
      await confirm(tester);
      expect(tries, ['-', 'right']);
      // Back where it was opened from.
      expect(find.text('open'), findsOneWidget);
      expect(find.textContaining('Could not remove'), findsNothing);
    });

    testWidgets('changing and removing a schedule asks for the password', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1200, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final setup = _GuardedSetup()
        ..templates = [
          const RecordingTemplate(id: 'sch_1', name: 'Nights'),
          const RecordingTemplate(id: 'sch_2', name: 'Days'),
        ];
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(body: RecordingTemplatesTab(setup: setup)),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Remove the schedule').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Remove schedule'));
      await tester.pumpAndSettle();
      await confirm(tester);
      expect(setup.tries, ['-', 'right']);
      expect(find.text('Removed “Nights”.'), findsOneWidget);
      expect(find.text('Nights'), findsNothing);
      expect(find.text('Days'), findsOneWidget);
    });

    testWidgets('cancelling the password keeps the schedule', (tester) async {
      tester.view.physicalSize = const Size(1200, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final setup = _GuardedSetup()
        ..templates = [const RecordingTemplate(id: 'sch_1', name: 'Nights')];
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(body: RecordingTemplatesTab(setup: setup)),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Remove the schedule'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Remove schedule'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(setup.tries, ['-']);
      // Not removed, and it doesn't say so.
      expect(find.textContaining('Removed'), findsNothing);
      expect(find.text('Nights'), findsOneWidget);
    });

    testWidgets('recording on motion asks for the password', (tester) async {
      tester.view.physicalSize = const Size(1200, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final setup = _GuardedSetup();
      final cams = [for (final c in FakeSource().cams) c];
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: RecordingTemplatesTab(setup: setup, cameras: cams),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('record-all-on-motion')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('apply-recording-defaults')));
      await tester.pumpAndSettle();
      await confirm(tester);
      expect(setup.calls, ['defaults -', 'defaults right']);
      expect(find.textContaining('now record'), findsOneWidget);
    });
  });
}

/// Recording schedules on a server that wants the password again before
/// any change to them, as for one that keeps less video.
class _GuardedSetup extends FakeSetup {
  final tries = <String>[];

  @override
  Future<SavedTemplates> setRecordingTemplates(
    List<RecordingTemplate> t, {
    Map<String, String> reassign = const {},
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    tries.add(confirmPassword.isEmpty ? '-' : confirmPassword);
    if (confirmPassword != 'right') throw _ask;
    return super.setRecordingTemplates(t, reassign: reassign);
  }

  @override
  Future<List<int>> applyRecordingDefaults({
    List<int> cameras = const [],
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    calls.add('defaults ${confirmPassword.isEmpty ? '-' : confirmPassword}');
    if (confirmPassword != 'right') throw _ask;
    return cameras.isEmpty ? [1, 2] : cameras;
  }
}
