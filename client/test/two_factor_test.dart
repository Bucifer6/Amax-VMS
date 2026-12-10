import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/ui/two_factor.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeTwoFactor implements TwoFactorSource {
  final calls = <String>[];

  @override
  Future<TwoFactorSetup> setupTwoFactor(String password) async {
    calls.add('setup $password');
    if (password != 'right') {
      throw const ApiException(403, 'your password is wrong');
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
