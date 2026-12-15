import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/ui/two_factor.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeTwoFactor implements TwoFactorSource {
  final calls = <String>[];

  /// Whether two-factor sign-in is already on at the server, as when it
  /// was turned on from another device: servers after 0.19.0 then want a
  /// code from the app in use before setting up another.
  bool alreadyOn = false;

  @override
  Future<TwoFactorSetup> setupTwoFactor(
    String password, {
    String code = '',
  }) async {
    calls.add('setup $password${code.isEmpty ? '' : ' $code'}');
    if (password != 'right') {
      throw const ApiException(403, 'your password is wrong');
    }
    if (alreadyOn && code != '654321') {
      throw TwoFactorRequired(
        403,
        code.isEmpty
            ? 'enter the code from the authenticator app you use now to '
                  'replace it'
            : 'that code is wrong or has expired',
      );
    }
    return (
      secret: 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
      uri: 'otpauth://totp/Amax%20VMS:jo?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
    );
  }

  @override
  Future<void> enableTwoFactor(String code) async {
    calls.add('enable $code');
    if (code != '123456') {
      throw const ApiException(400, 'that code is wrong or has expired');
    }
  }

  @override
  Future<void> disableTwoFactor(String code) async {
    calls.add('disable $code');
  }
}

Future<bool?> open(WidgetTester tester, FakeTwoFactor src, bool enabled) async {
  bool? result = false;
  var popped = false;
  await tester.pumpWidget(
    MaterialApp(
      home: Builder(
        builder: (context) => Scaffold(
          body: TextButton(
            onPressed: () async {
              result = await showDialog<bool>(
                context: context,
                builder: (_) => TwoFactorDialog(source: src, enabled: enabled),
              );
              popped = true;
            },
            child: const Text('open'),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('open'));
  await tester.pumpAndSettle();
  return popped ? result : null;
}

void main() {
  testWidgets('turning on: password, then QR code and key, then a code', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 1400);
    addTearDown(tester.view.resetPhysicalSize);
    final src = FakeTwoFactor();
    await open(tester, src, false);

    await tester.enterText(find.byKey(const Key('2fa-password')), 'wrong');
    await tester.tap(find.text('Continue'));
    await tester.pumpAndSettle();
    expect(find.text('your password is wrong'), findsOneWidget);

    await tester.enterText(find.byKey(const Key('2fa-password')), 'right');
    await tester.tap(find.text('Continue'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('2fa-qr')), findsOneWidget);
    expect(
      find.text('JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP'),
      findsOneWidget,
    );

    await tester.enterText(find.byKey(const Key('2fa-code')), '000000');
    await tester.tap(find.text('Turn on'));
    await tester.pumpAndSettle();
    expect(find.text('that code is wrong or has expired'), findsOneWidget);

    await tester.enterText(find.byKey(const Key('2fa-code')), '123 456');
    await tester.tap(find.text('Turn on'));
    await tester.pumpAndSettle();
    expect(find.byType(TwoFactorDialog), findsNothing);
    expect(src.calls, [
      'setup wrong',
      'setup right',
      'enable 000000',
      'enable 123456',
    ]);
  });

  testWidgets('when it is already on, it asks for the code in use', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 1400);
    addTearDown(tester.view.resetPhysicalSize);
    // The account turned it on from another device since this app looked.
    final src = FakeTwoFactor()..alreadyOn = true;
    await open(tester, src, false);
    await tester.enterText(find.byKey(const Key('2fa-password')), 'right');
    await tester.tap(find.text('Continue'));
    await tester.pumpAndSettle();
    // Not a failure: the code field shows, with why, and the password
    // stays.
    expect(find.byKey(const Key('2fa-error')), findsNothing);
    expect(
      find.text(
        'Two-factor sign-in is already on for your account. To use another '
        'app, enter a code from the one you use now.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const Key('2fa-current-code')), findsOneWidget);
    expect(
      tester
          .widget<TextField>(find.byKey(const Key('2fa-current-code')))
          .focusNode!
          .hasFocus,
      isTrue,
    );
    expect(find.byKey(const Key('2fa-qr')), findsNothing);

    await tester.enterText(find.byKey(const Key('2fa-current-code')), '000000');
    await tester.tap(find.text('Continue'));
    await tester.pumpAndSettle();
    expect(find.text('that code is wrong or has expired'), findsOneWidget);

    await tester.enterText(
      find.byKey(const Key('2fa-current-code')),
      '654 321',
    );
    await tester.tap(find.text('Continue'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('2fa-qr')), findsOneWidget);
    // The new app's code starts empty.
    expect(
      tester
          .widget<TextField>(find.byKey(const Key('2fa-code')))
          .controller!
          .text,
      '',
    );
    await tester.enterText(find.byKey(const Key('2fa-code')), '123456');
    await tester.tap(find.text('Turn on'));
    await tester.pumpAndSettle();
    expect(find.byType(TwoFactorDialog), findsNothing);
    expect(src.calls, [
      'setup right',
      'setup right 000000',
      'setup right 654321',
      'enable 123456',
    ]);
  });

  testWidgets('turning off needs a current code', (tester) async {
    final src = FakeTwoFactor();
    await open(tester, src, true);
    expect(find.byKey(const Key('2fa-password')), findsNothing);
    await tester.enterText(find.byKey(const Key('2fa-code')), '654321');
    await tester.tap(find.text('Turn off'));
    await tester.pumpAndSettle();
    expect(find.byType(TwoFactorDialog), findsNothing);
    expect(src.calls, ['disable 654321']);
  });
}
