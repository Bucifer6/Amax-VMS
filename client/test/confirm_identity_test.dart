import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/history_retention.dart';
import 'package:amax_vms/screens/setup.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/confirm_identity.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'setup_test.dart' show FakeSetup;

/// Event history settings that need the password, and the code with
/// [twoFactor], to keep history for less time.
class FakeHistory implements HistorySource {
  HistorySettings settings = const HistorySettings(keptDays: 365);
  bool twoFactor = false;
  bool older = false;
  final asked = <String>[];

  @override
  Future<HistorySettings> historySettings() async {
    if (older) throw const NotOnServer(404, 'The server answered 404.');
    return settings;
  }

  @override
  Future<HistorySettings> setHistorySettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) async {
    asked.add('$retentionDays ${password.isEmpty ? '-' : password} $code');
    final was = settings.retentionDays;
    final less = retentionDays != 0 && (was == 0 || retentionDays < was);
    if (less && (password.isEmpty || twoFactor && code.isEmpty)) {
      throw PasswordRequired(
        403,
        twoFactor
            ? 'enter your password and the code from your authenticator '
                  'app to keep event history for less time'
            : 'enter your password to keep event history for less time',
        twoFactor: twoFactor,
      );
    }
    if (less && (password != 'right' || twoFactor && code != '123456')) {
      throw PasswordRequired(
        403,
        'your password or code is wrong',
        twoFactor: twoFactor,
      );
    }
    return settings = HistorySettings(
      retentionDays: retentionDays,
      keptDays: retentionDays == 0 ? 365 : retentionDays,
    );
  }
}

Widget _app(Widget child) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Scaffold(body: child),
);

void main() {
  group('withIdentity', () {
    Future<BuildContext> pumpContext(WidgetTester tester) async {
      late BuildContext ctx;
      await tester.pumpWidget(
        _app(
          Builder(
            builder: (context) {
              ctx = context;
              return const SizedBox();
            },
          ),
        ),
      );
      return ctx;
    }

    testWidgets('runs without asking when the server needs nothing', (
      tester,
    ) async {
      final ctx = await pumpContext(tester);
      final calls = <String>[];
      final got = await withIdentity(ctx, (p, c) async {
        calls.add('$p/$c');
        return 7;
      });
      expect(got, 7);
      expect(calls, ['/']);
      expect(find.byType(AlertDialog), findsNothing);
    });

    testWidgets('cancelling the password gives null', (tester) async {
      final ctx = await pumpContext(tester);
      final calls = <String>[];
      final result = withIdentity(ctx, (p, c) async {
        calls.add(p);
        throw const PasswordRequired(403, 'enter your password to do it');
      });
      await tester.pumpAndSettle();
      expect(find.text('Confirm it’s you'), findsOneWidget);
      expect(find.text('Enter your password to do it.'), findsOneWidget);
      // Nothing is sent without a password.
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(find.text('Enter your password.'), findsOneWidget);
      expect(calls, ['']);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(await result, isNull);
    });

    testWidgets('other errors come through with the server\'s message', (
      tester,
    ) async {
      final ctx = await pumpContext(tester);
      var n = 0;
      final result = withIdentity<int>(ctx, (p, c) async {
        if (n++ == 0) {
          throw const PasswordRequired(403, 'enter your password to do it');
        }
        throw const ApiException(
          429,
          'too many failed attempts; try again in 15 minutes',
        );
      });
      Object? error;
      result.catchError((Object e) {
        error = e;
        return 0;
      });
      await tester.pumpAndSettle();
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        'guess',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsNothing);
      expect(
        error,
        isA<ApiException>().having((e) => e.statusCode, 'status', 429),
      );
    });
  });

  group('settings backup', () {
    late List<MethodCall> saves;

    /// The backup file the person picks to restore.
    String? opened;

    setUp(() {
      saves = [];
      opened = null;
      // The save dialog: the person cancels it.
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(
            const MethodChannel('plugins.flutter.io/file_selector'),
            (call) async {
              if (call.method == 'openFile') {
                return opened == null ? null : [opened];
              }
              saves.add(call);
              return null;
            },
          );
    });

    tearDown(
      () => TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(
            const MethodChannel('plugins.flutter.io/file_selector'),
            null,
          ),
    );

    Future<void> startBackup(WidgetTester tester) async {
      await tester.tap(find.byKey(const ValueKey('backup-make')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('passphrase')),
        'long passphrase',
      );
      await tester.enterText(
        find.byKey(const ValueKey('passphrase-again')),
        'long passphrase',
      );
      await tester.tap(find.text('Make backup'));
      await tester.pumpAndSettle();
    }

    testWidgets('a sign-in a while ago asks for the password again', (
      tester,
    ) async {
      final s = FakeSetup()..stepUp = true;
      await tester.pumpWidget(_app(BackupTab(setup: s)));
      await startBackup(tester);
      expect(
        find.text('Enter your password to make a backup.'),
        findsOneWidget,
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        'wrong',
      );
      await tester.tap(find.text('Make the backup'));
      await tester.pumpAndSettle();
      expect(find.text('Your password or code is wrong.'), findsOneWidget);
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        'right',
      );
      await tester.tap(find.text('Make the backup'));
      await tester.pumpAndSettle();
      expect(s.calls, ['backup -', 'backup wrong', 'backup right']);
      expect(find.byType(AlertDialog), findsNothing);
      // The backup was made: the app asked where to save it.
      expect(saves.single.method, 'getSavePath');
    });

    testWidgets('a recent sign-in makes the backup at once', (tester) async {
      final s = FakeSetup();
      await tester.pumpWidget(_app(BackupTab(setup: s)));
      await startBackup(tester);
      expect(find.text('Confirm it’s you'), findsNothing);
      expect(s.calls, ['backup -']);
      expect(saves.single.method, 'getSavePath');
    });

    testWidgets('cancelling the password makes no backup', (tester) async {
      final s = FakeSetup()..stepUp = true;
      await tester.pumpWidget(_app(BackupTab(setup: s)));
      await startBackup(tester);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(s.calls, ['backup -']);
      expect(saves, isEmpty);
      final button = tester.widget<ButtonStyleButton>(
        find.ancestor(
          of: find.text('Make a backup…'),
          matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
        ),
      );
      expect(button.onPressed, isNotNull);
    });

    // Servers after 0.19.0 want the password before a restore too. The
    // server reads the whole file before it asks, so the app asks first
    // and sends it with the file: a large backup goes up once.
    Future<FakeSetup> startRestore(
      WidgetTester tester, {
      bool stepUp = true,
      bool twoFactor = false,
    }) async {
      final dir = Directory.systemTemp.createTempSync('amax-restore');
      addTearDown(() => dir.deleteSync(recursive: true));
      opened = (File(
        '${dir.path}/settings.amaxbackup',
      )..writeAsBytesSync([1, 2, 3])).path;
      final s = FakeSetup()..stepUp = stepUp;
      await tester.pumpWidget(_app(BackupTab(setup: s, twoFactor: twoFactor)));
      await tester.tap(find.byKey(const ValueKey('backup-restore')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('passphrase')),
        'long passphrase',
      );
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Restore and restart'));
      await tester.pump();
      // The file is read from disk, outside the test's clock.
      for (
        var i = 0;
        i < 40 && find.text('Confirm it’s you').evaluate().isEmpty;
        i++
      ) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pump();
      }
      await tester.pumpAndSettle();
      return s;
    }

    Future<void> give(WidgetTester tester, String password) async {
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        password,
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
    }

    testWidgets('the restore dialog says what is replaced and what stays', (
      tester,
    ) async {
      final dir = Directory.systemTemp.createTempSync('amax-restore');
      addTearDown(() => dir.deleteSync(recursive: true));
      opened = (File(
        '${dir.path}/settings.amaxbackup',
      )..writeAsBytesSync([1, 2, 3])).path;
      await tester.pumpWidget(_app(BackupTab(setup: FakeSetup())));
      await tester.tap(find.byKey(const ValueKey('backup-restore')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('passphrase')),
        'long passphrase',
      );
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();
      expect(find.text('Replace this server’s settings?'), findsOneWidget);
      expect(find.textContaining('Recordings stay.'), findsNothing);
      expect(
        find.textContaining('alarms, incidents, bookmarks, exports, door '),
        findsOneWidget,
      );
      expect(find.textContaining('Everyone is signed out'), findsOneWidget);
      expect(find.textContaining('Servers up to 0.19.0'), findsOneWidget);
    });

    testWidgets('it says older servers put back the backup’s sessions', (
      tester,
    ) async {
      // Up to 0.19.0 a restore put the backup's whole database in place,
      // sessions included: whoever signed in since the backup (on a new
      // server, everyone) was signed out, and the backup's sessions
      // worked again. Nobody was simply kept signed in, and the server
      // did not keep its own history.
      final dir = Directory.systemTemp.createTempSync('amax-restore');
      addTearDown(() => dir.deleteSync(recursive: true));
      opened = (File(
        '${dir.path}/settings.amaxbackup',
      )..writeAsBytesSync([1, 2, 3])).path;
      await tester.pumpWidget(_app(BackupTab(setup: FakeSetup())));
      expect(
        find.textContaining(
          'Servers after 0.19.0 keep their history and recordings, and '
          'everyone signs in again.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('backup-restore')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('passphrase')),
        'long passphrase',
      );
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();
      expect(find.textContaining('keep everyone signed in'), findsNothing);
      expect(
        find.textContaining(
          'Servers up to 0.19.0 put back the backup’s history and sessions '
          'instead, so anyone who signed in since the backup signs in again.',
        ),
        findsOneWidget,
      );
    });

    testWidgets('a restore asks for the password first and sends it once', (
      tester,
    ) async {
      final s = await startRestore(tester);
      // Nothing is sent before the password.
      expect(s.calls, isEmpty);
      expect(
        find.text('Enter your password to restore a backup.'),
        findsOneWidget,
      );
      await give(tester, 'right');
      expect(s.calls, ['restore right']);
      expect(find.text('Backup restored'), findsOneWidget);
      expect(find.textContaining('From old-nvr'), findsOneWidget);
    });

    testWidgets('a wrong password for a restore is asked for again', (
      tester,
    ) async {
      final s = await startRestore(tester);
      await give(tester, 'wrong');
      expect(find.text('Your password or code is wrong.'), findsOneWidget);
      await give(tester, 'right');
      expect(s.calls, ['restore wrong', 'restore right']);
      expect(find.text('Backup restored'), findsOneWidget);
    });

    testWidgets('with two-factor sign-in a restore asks for the code too', (
      tester,
    ) async {
      final s = await startRestore(tester, twoFactor: true);
      expect(
        find.text(
          'Enter your password and the code from your authenticator app '
          'to restore a backup.',
        ),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('identity-code')), findsOneWidget);
      await tester.enterText(
        find.byKey(const ValueKey('identity-code')),
        '123 456',
      );
      await give(tester, 'right');
      expect(s.calls, ['restore right 123456']);
    });

    testWidgets('a server that does not ask restores with the password too', (
      tester,
    ) async {
      // Servers up to 0.19.0 ignore it.
      final s = await startRestore(tester, stepUp: false);
      await give(tester, 'anything');
      expect(s.calls, ['restore anything']);
      expect(find.text('Backup restored'), findsOneWidget);
    });

    testWidgets('cancelling the password restores nothing', (tester) async {
      final s = await startRestore(tester);
      expect(find.text('Confirm it’s you'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(s.calls, isEmpty);
      expect(find.text('Backup restored'), findsNothing);
      expect(find.byType(SnackBar), findsNothing);
      final button = tester.widget<ButtonStyleButton>(
        find.ancestor(
          of: find.text('Restore from a backup…'),
          matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
        ),
      );
      expect(button.onPressed, isNotNull);
    });
  });

  group('event history', () {
    testWidgets('shows how long it is kept and changes it with the password', (
      tester,
    ) async {
      final src = FakeHistory()..twoFactor = true;
      await tester.pumpWidget(_app(HistoryRetentionTile(source: src)));
      await tester.pumpAndSettle();
      expect(
        find.text(
          'Alarms, door events, external data and the search index are '
          'kept as long as the video: 365 days now.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Change'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('For a number of days'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byKey(const ValueKey('history-days')), '3');
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(find.text('Keep it for 7 to 3660 days.'), findsOneWidget);
      expect(src.asked, isEmpty);

      await tester.enterText(find.byKey(const ValueKey('history-days')), '90');
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(
        find.text(
          'Enter your password and the code from your authenticator app to '
          'keep event history for less time.',
        ),
        findsOneWidget,
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        'right',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Code from your authenticator app'),
        '123 456',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(src.asked, ['90 - ', '90 right 123456']);
      expect(src.settings.retentionDays, 90);
      expect(
        find.text(
          'Alarms, door events, external data and the search index are '
          'kept for 90 days, then deleted.',
        ),
        findsOneWidget,
      );
      expect(
        find.text('Event history is now kept for 90 days.'),
        findsOneWidget,
      );

      // Following the video again is longer: no password.
      await tester.tap(find.text('Change'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('As long as the video'));
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(src.asked.last, '0 - ');
      expect(src.settings.followsVideo, isTrue);
    });

    testWidgets('a change another admin makes shows at once', (tester) async {
      final src = FakeHistory();
      final board = Board(FakeSource());
      addTearDown(board.dispose);
      await tester.pumpWidget(
        _app(HistoryRetentionTile(source: src, board: board)),
      );
      await tester.pumpAndSettle();
      expect(find.textContaining('kept as long as the video'), findsOneWidget);
      src.settings = const HistorySettings(retentionDays: 30, keptDays: 30);
      board.apply(
        VmsEvent(
          id: 'h',
          type: 'history_settings.changed',
          at: DateTime.now(),
          data: const {'retention_days': 30},
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.text(
          'Alarms, door events, external data and the search index are '
          'kept for 30 days, then deleted.',
        ),
        findsOneWidget,
      );
    });

    testWidgets('older servers leave it out', (tester) async {
      final src = FakeHistory()..older = true;
      await tester.pumpWidget(_app(HistoryRetentionTile(source: src)));
      await tester.pumpAndSettle();
      expect(find.text('Event history'), findsNothing);
    });
  });
}
