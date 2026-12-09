import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/connect.dart';
import 'package:amax_vms/state/saved.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

/// Asks to trust the certificate until it is pinned, then logs in.
class FakeClient extends ApiClient {
  FakeClient(super.base, {super.pinnedFingerprint});

  static const fp =
      '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef';

  @override
  Future<User> login(String username, String password) async {
    if (pinnedFingerprint != fp) {
      throw const UntrustedCertificate(fp, changed: false);
    }
    if (password != 'right') {
      throw const ApiException(401, 'wrong username or password');
    }
    return User(id: 1, username: username, role: 'admin');
  }
}

void main() {
  testWidgets('first connection asks to trust the certificate, then logs in', (
    tester,
  ) async {
    User? loggedIn;
    SavedServer? saved;
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectScreen(
          saved: const SavedServer(),
          clientFactory: (base, fp) => FakeClient(base, pinnedFingerprint: fp),
          onConnected: (_, u) => loggedIn = u,
          onSave: (s) async => saved = s,
        ),
      ),
    );
    await tester.enterText(find.byKey(const Key('address')), '10.0.0.2');
    await tester.enterText(find.byKey(const Key('username')), 'john');
    await tester.enterText(find.byKey(const Key('password')), 'wrong');
    await tester.tap(find.text('Log in'));
    await settle(tester);

    expect(find.text('Trust this server?'), findsOneWidget);
    expect(find.textContaining('0123 4567 89ab'), findsOneWidget);
    await tester.tap(find.text('They match, trust it'));
    await settle(tester);

    // Trusted now, but the password is wrong.
    expect(find.text('wrong username or password'), findsOneWidget);
    expect(loggedIn, isNull);

    await tester.enterText(find.byKey(const Key('password')), 'right');
    await tester.tap(find.text('Log in'));
    await settle(tester);
    expect(loggedIn?.username, 'john');
    expect(saved?.fingerprint, FakeClient.fp);
    expect(saved?.address, '10.0.0.2');
  });

  testWidgets('declining the certificate does not log in', (tester) async {
    User? loggedIn;
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectScreen(
          saved: const SavedServer(address: '10.0.0.2', username: 'john'),
          clientFactory: (base, fp) => FakeClient(base, pinnedFingerprint: fp),
          onConnected: (_, u) => loggedIn = u,
        ),
      ),
    );
    await tester.enterText(find.byKey(const Key('password')), 'right');
    await tester.tap(find.text('Log in'));
    await settle(tester);
    await tester.tap(find.text('Cancel'));
    await settle(tester);
    expect(loggedIn, isNull);
    expect(find.textContaining('not trusted'), findsOneWidget);
  });
}

/// Lets async work and dialog animations finish. pumpAndSettle would wait
/// forever while the busy spinner turns.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 10; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}
