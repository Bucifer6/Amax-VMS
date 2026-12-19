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
  Future<SetupInfo> setupInfo() async {
    if (pinnedFingerprint != fp) {
      throw const UntrustedCertificate(fp, changed: false);
    }
    return const SetupInfo(needed: false);
  }

  @override
  Future<User> login(String username, String password, {String? code}) async {
    if (pinnedFingerprint != fp) {
      throw const UntrustedCertificate(fp, changed: false);
    }
    if (password != 'right') {
      throw const ApiException(401, 'wrong username or password');
    }
    if (username == 'guard' && code != '123456') {
      throw TwoFactorRequired(
        401,
        code == null
            ? 'enter the code from your authenticator app'
            : 'that code is wrong or has expired',
      );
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
    await tester.ensureVisible(find.text('Log in'));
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
    await tester.ensureVisible(find.text('Log in'));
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
    await tester.ensureVisible(find.text('Log in'));
    await tester.tap(find.text('Log in'));
    await settle(tester);
    await tester.tap(find.text('Cancel'));
    await settle(tester);
    expect(loggedIn, isNull);
    expect(find.textContaining('not trusted'), findsOneWidget);
  });

  testWidgets('an account with two-factor sign-in asks for the code', (
    tester,
  ) async {
    User? loggedIn;
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectScreen(
          saved: const SavedServer(
            address: '10.0.0.2',
            fingerprint: FakeClient.fp,
          ),
          clientFactory: (base, fp) => FakeClient(base, pinnedFingerprint: fp),
          onConnected: (_, u) => loggedIn = u,
        ),
      ),
    );
    await tester.enterText(find.byKey(const Key('username')), 'guard');
    await tester.enterText(find.byKey(const Key('password')), 'right');
    await tester.ensureVisible(find.text('Log in'));
    await tester.tap(find.text('Log in'));
    await settle(tester);
    expect(loggedIn, isNull);
    expect(find.byKey(const Key('code')), findsOneWidget);
    expect(find.byKey(const Key('error')), findsNothing);

    await tester.enterText(find.byKey(const Key('code')), '000000');
    await tester.ensureVisible(find.text('Log in'));
    await tester.tap(find.text('Log in'));
    await settle(tester);
    expect(find.text('that code is wrong or has expired'), findsOneWidget);
    expect(loggedIn, isNull);

    await tester.enterText(find.byKey(const Key('password')), 'right');
    await tester.enterText(find.byKey(const Key('code')), '123 456');
    await tester.ensureVisible(find.text('Log in'));
    await tester.tap(find.text('Log in'));
    await settle(tester);
    expect(loggedIn?.username, 'guard');
  });

  testWidgets('scanning a server\'s QR code fills in its remote address', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(500, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    RelayAddress? dialled;
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectScreen(
          saved: const SavedServer(),
          scanQr: (_) async => 'amaxvms://add?name=Office&relay=relay.example.com%3A8443&site=3f0a9c2e7d4b51a8e6c0',
          clientFactory: (base, fp) => FakeClient(base, pinnedFingerprint: fp),
          relayClientFactory: (a) async {
            dialled = a;
            return FakeClient(
              Uri.parse('https://127.0.0.1:1'),
              pinnedFingerprint: FakeClient.fp,
            );
          },
          onConnected: (_, _) {},
        ),
      ),
    );
    await tester.tap(find.byKey(const Key('scan-qr')));
    await settle(tester);
    final box = tester.widget<TextField>(find.byKey(const Key('address')));
    expect(box.controller!.text, 'relay.example.com:8443/3f0a9c2e7d4b51a8e6c0');
    expect(find.textContaining('Adding Office'), findsOneWidget);

    await tester.enterText(find.byKey(const Key('username')), 'john');
    await tester.enterText(find.byKey(const Key('password')), 'right');
    await tester.ensureVisible(find.text('Log in'));
    await tester.tap(find.text('Log in'));
    await settle(tester);
    expect(dialled?.siteId, '3f0a9c2e7d4b51a8e6c0');
    expect(dialled?.port, 8443);
  });

  testWidgets('a pasted QR code link becomes the remote address', (
    tester,
  ) async {
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectScreen(
          saved: const SavedServer(),
          scanQr: null,
          onConnected: (_, _) {},
        ),
      ),
    );
    expect(find.byKey(const Key('scan-qr')), findsNothing);
    await tester.enterText(
      find.byKey(const Key('address')),
      'amaxvms://add?relay=relay.example.com&site=3f0a9c2e7d4b51a8e6c0',
    );
    await tester.pump();
    final box = tester.widget<TextField>(find.byKey(const Key('address')));
    expect(box.controller!.text, 'relay.example.com/3f0a9c2e7d4b51a8e6c0');
  });
}

/// Lets async work and dialog animations finish. pumpAndSettle would wait
/// forever while the busy spinner turns.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 10; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}
