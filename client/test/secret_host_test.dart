import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/integrations.dart';
import 'package:amax_vms/screens/rules.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'settings_test.dart' show FakeAdmin, app;

/// Answers as servers after 0.19.0 do: a saved password or join key is
/// only sent to the server it was typed for, and saving another server
/// without it is refused (SEC-4).
class StrictAdmin extends FakeAdmin {
  /// Each save, with the secret given ('-' for none).
  final sent = <String>[];

  /// Where the saved email password was typed for, as the server keeps
  /// it; null for none.
  String? mailFor;

  @override
  Future<MailSettings> setMail(MailSettings m, {String password = ''}) async {
    sent.add('mail ${m.host}:${m.port} ${m.security} ${password.or}');
    // No user name means no sign-in: ApiClient.setMail sends
    // clear_password then, and the server drops the saved password
    // without checking where it would go.
    final clear = m.username.isEmpty;
    if (password.isEmpty &&
        !clear &&
        mailFor != null &&
        m.host.isNotEmpty &&
        m.serverKey != mailFor) {
      throw const ApiException(
        400,
        'the email server has changed, so enter its password again',
      );
    }
    if (password.isNotEmpty) {
      mailFor = m.serverKey;
    } else if (clear) {
      mailFor = null;
    }
    return MailSettings(
      host: m.host,
      port: m.port,
      security: m.security,
      username: m.username,
      from: m.from,
      passwordSet: mailFor != null,
    );
  }

  @override
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  }) async {
    sent.add('relay $address ${joinKey.or}');
    final was = remote_;
    if (joinKey.isEmpty &&
        was.joinKeySet &&
        address.isNotEmpty &&
        relayKey(address) != relayKey(was.address)) {
      throw const ApiException(
        400,
        'the relay has changed, so enter its join key again',
      );
    }
    return remote_ = RemoteAccess(
      address: address,
      siteId: '0123456789abcdef0123',
      appAddress: '$address/0123456789abcdef0123',
      joinKeySet: joinKey.isNotEmpty || was.joinKeySet,
      waiting: 3,
    );
  }

  @override
  Future<Integration> saveIntegration(
    Integration i, {
    String password = '',
    bool clearPassword = false,
  }) async {
    sent.add('broker ${i.address} tls ${i.tls} ${password.or}');
    final was = integrations_.where((x) => x.id == i.id).firstOrNull;
    if (password.isEmpty &&
        !clearPassword &&
        was != null &&
        was.passwordSet &&
        (endpointKey(i.address) != endpointKey(was.address) ||
            was.tls && !i.tls)) {
      throw const ApiException(
        400,
        'the broker\'s address or TLS setting has changed, so enter its '
        'password again',
      );
    }
    return i;
  }
}

extension on String {
  String get or => this.isEmpty ? '-' : this;
}

/// Opens [dialog] over an empty page, as the settings pages do.
Future<void> openDialog(WidgetTester tester, Widget dialog) async {
  tester.view.physicalSize = const Size(1000, 1400);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Builder(
        builder: (context) => Scaffold(
          body: TextButton(
            onPressed: () =>
                showDialog<void>(context: context, builder: (_) => dialog),
            child: const Text('Open'),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
}

/// Whether the field with [key] has the keyboard.
bool focused(WidgetTester tester, String key) => tester
    .widget<EditableText>(
      find.descendant(
        of: find.byKey(ValueKey(key)),
        matching: find.byType(EditableText),
      ),
    )
    .focusNode
    .hasFocus;

/// The decoration of the field with [key].
InputDecoration decoration(WidgetTester tester, String key) =>
    tester.widget<TextField>(find.byKey(ValueKey(key))).decoration!;

void main() {
  group('the same server, as the server tells', () {
    test('email: case, a trailing dot, port and security', () {
      const office = MailSettings(
        host: 'smtp.office365.com',
        port: 587,
        security: 'starttls',
      );
      expect(
        const MailSettings(
          host: ' SMTP.Office365.com. ',
          port: 587,
          security: 'starttls',
        ).serverKey,
        office.serverKey,
      );
      for (final other in const [
        MailSettings(host: 'mail.attacker.example', port: 465, security: 'tls'),
        MailSettings(
          host: 'smtp.office365.com',
          port: 2525,
          security: 'starttls',
        ),
        MailSettings(host: 'smtp.office365.com', port: 587, security: 'none'),
        MailSettings(host: 'smtp.office365.com', port: 587, security: 'tls'),
      ]) {
        expect(other.serverKey, isNot(office.serverKey), reason: other.host);
      }
    });

    test('a broker: case and a trailing dot, but not another port', () {
      expect(
        endpointKey('Broker.Corp.Example.:8883'),
        endpointKey('broker.corp.example:8883'),
      );
      expect(
        endpointKey('broker.corp.example:1883'),
        isNot(endpointKey('broker.corp.example:8883')),
      );
      // Without a port it is another server, as the server sees it.
      expect(
        endpointKey('broker.corp.example'),
        isNot(endpointKey('broker.corp.example:1883')),
      );
      expect(endpointKey('[FE80::1]:1883'), '[fe80::1]:1883');
      expect(endpointKey('fe80::1'), '[fe80::1]:');
    });

    test('a relay: https://, a slash and the usual :443', () {
      expect(relayKey('relay.example.com'), 'relay.example.com:443');
      expect(relayKey(' https://Relay.Example.com/ '), 'relay.example.com:443');
      expect(relayKey('relay.example.com:443'), 'relay.example.com:443');
      expect(relayKey('relay.example.com:8443'), 'relay.example.com:8443');
      expect(relayKey(''), '');
    });
  });

  group('email', () {
    const saved = MailSettings(
      host: 'smtp.office365.com',
      port: 587,
      security: 'starttls',
      username: 'vms@corp.example',
      passwordSet: true,
      from: 'vms@corp.example',
    );

    StrictAdmin admin() => StrictAdmin()..mailFor = saved.serverKey;

    testWidgets('another server asks for the password before saving', (
      tester,
    ) async {
      final a = admin();
      await openDialog(tester, MailDialog(source: a, mail: saved));
      expect(decoration(tester, 'mail-password').labelText, 'Password');

      await tester.enterText(
        find.widgetWithText(TextField, 'Server'),
        'mail.attacker.example',
      );
      await tester.pump();
      expect(
        decoration(tester, 'mail-password').labelText,
        'Password (required)',
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      // Nothing was sent: the field says why and has the keyboard.
      expect(a.sent, isEmpty);
      expect(
        decoration(tester, 'mail-password').errorText,
        'The server, port or security has changed, so enter its password '
        'again.',
      );
      expect(focused(tester, 'mail-password'), isTrue);

      await tester.enterText(find.byKey(const ValueKey('mail-password')), 'pw');
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['mail mail.attacker.example:587 starttls pw']);
      expect(find.byType(MailDialog), findsNothing);
    });

    testWidgets('so do another port and other security, and the test', (
      tester,
    ) async {
      final a = admin();
      await openDialog(tester, MailDialog(source: a, mail: saved));
      await tester.enterText(find.widgetWithText(TextField, 'Port'), '2525');
      await tester.enterText(
        find.widgetWithText(TextField, 'Send a test to'),
        'me@corp.example',
      );
      await tester.tap(find.text('Save and send test'));
      await tester.pumpAndSettle();
      expect(a.sent, isEmpty);
      expect(focused(tester, 'mail-password'), isTrue);

      await tester.enterText(find.widgetWithText(TextField, 'Port'), '587');
      await tester.pump();
      expect(decoration(tester, 'mail-password').errorText, isNull);
      await tester.tap(find.text('STARTTLS (port 587)'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('None (trusted relay)').last);
      await tester.pumpAndSettle();
      expect(
        decoration(tester, 'mail-password').labelText,
        'Password (required)',
      );
    });

    testWidgets('the same server typed differently keeps the password', (
      tester,
    ) async {
      final a = admin();
      await openDialog(tester, MailDialog(source: a, mail: saved));
      await tester.enterText(
        find.widgetWithText(TextField, 'Server'),
        'SMTP.Office365.com.',
      );
      await tester.pump();
      expect(decoration(tester, 'mail-password').labelText, 'Password');
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['mail SMTP.Office365.com.:587 starttls -']);
      expect(find.byType(MailDialog), findsNothing);
    });

    testWidgets('another server with no user name needs no password', (
      tester,
    ) async {
      // A relay on the site's network that takes mail without signing in:
      // with no user name the saved password is dropped, not sent.
      final a = admin();
      await openDialog(tester, MailDialog(source: a, mail: saved));
      await tester.enterText(
        find.widgetWithText(TextField, 'Server'),
        'relay.corp.example',
      );
      await tester.pump();
      expect(
        decoration(tester, 'mail-password').labelText,
        'Password (required)',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'User name (optional)'),
        '',
      );
      await tester.pump();
      expect(decoration(tester, 'mail-password').labelText, 'Password');
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['mail relay.corp.example:587 starttls -']);
      expect(find.byType(MailDialog), findsNothing);
    });

    testWidgets('the server\'s refusal still shows', (tester) async {
      // Email was turned off: the app can't tell which server the saved
      // password was typed for, but the server can.
      // A user name, or the app clears the password and the server has
      // nothing to refuse.
      final a = admin();
      await openDialog(
        tester,
        MailDialog(
          source: a,
          mail: const MailSettings(username: 'vms', passwordSet: true),
        ),
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Server'),
        'smtp.new.example',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'From address'),
        'vms@corp.example',
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['mail smtp.new.example:587 starttls -']);
      expect(
        find.text('the email server has changed, so enter its password again'),
        findsOneWidget,
      );
    });
  });

  group('an MQTT broker', () {
    const bms = Integration(
      id: 3,
      type: 'mqtt',
      name: 'BMS',
      enabled: true,
      address: 'broker.corp.example:8883',
      tls: true,
      username: 'vms',
      passwordSet: true,
      topics: ['site/#'],
    );

    StrictAdmin admin() => StrictAdmin()..integrations_ = [bms];

    testWidgets('another address asks for the password before saving', (
      tester,
    ) async {
      final a = admin();
      await openDialog(tester, IntegrationDialog(source: a, current: bms));
      await tester.enterText(
        find.widgetWithText(TextField, 'Broker address'),
        'broker.attacker.example:8883',
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, isEmpty);
      expect(
        decoration(tester, 'broker-password').errorText,
        'The broker has changed, so enter its password again.',
      );
      expect(
        decoration(tester, 'broker-password').labelText,
        'Password (required)',
      );
      expect(focused(tester, 'broker-password'), isTrue);

      await tester.enterText(
        find.byKey(const ValueKey('broker-password')),
        'pw',
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['broker broker.attacker.example:8883 tls true pw']);
    });

    testWidgets('turning TLS off asks for it too, turning it on doesn\'t', (
      tester,
    ) async {
      final a = admin();
      await openDialog(tester, IntegrationDialog(source: a, current: bms));
      await tester.tap(find.widgetWithText(SwitchListTile, 'Use TLS'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, isEmpty);
      expect(
        decoration(tester, 'broker-password').errorText,
        'TLS is off now, so enter the password again.',
      );
      expect(focused(tester, 'broker-password'), isTrue);
    });

    testWidgets('the same broker typed differently keeps the password', (
      tester,
    ) async {
      final a = admin();
      await openDialog(tester, IntegrationDialog(source: a, current: bms));
      await tester.enterText(
        find.widgetWithText(TextField, 'Broker address'),
        'Broker.Corp.Example:8883',
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['broker Broker.Corp.Example:8883 tls true -']);
      expect(find.byType(IntegrationDialog), findsNothing);
    });
  });

  group('the relay', () {
    StrictAdmin admin() => StrictAdmin()
      ..remote_ = const RemoteAccess(
        address: 'relay.example.com',
        joinKeySet: true,
        siteId: '0123456789abcdef0123',
        appAddress: 'relay.example.com/0123456789abcdef0123',
        waiting: 3,
      );

    Future<void> openRemote(WidgetTester tester, StrictAdmin a) async {
      tester.view.physicalSize = const Size(1000, 1600);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(app(a));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'System'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Change remote access'));
      await tester.pumpAndSettle();
    }

    testWidgets('another relay or port asks for the join key', (tester) async {
      final a = admin();
      await openRemote(tester, a);
      await tester.enterText(
        find.widgetWithText(TextField, 'Relay address'),
        'relay.example.com:8443',
      );
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(a.sent, isEmpty);
      expect(
        decoration(tester, 'relay-join-key').errorText,
        'The relay has changed, so enter its join key again.',
      );
      expect(
        decoration(tester, 'relay-join-key').labelText,
        'Join key (required)',
      );
      expect(focused(tester, 'relay-join-key'), isTrue);

      await tester.enterText(
        find.byKey(const ValueKey('relay-join-key')),
        'k2',
      );
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['relay relay.example.com:8443 k2']);
      await tester.pump(const Duration(seconds: 4));
    });

    testWidgets('the same relay typed differently keeps the key', (
      tester,
    ) async {
      final a = admin();
      await openRemote(tester, a);
      await tester.enterText(
        find.widgetWithText(TextField, 'Relay address'),
        'https://Relay.Example.com:443/',
      );
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(a.sent, ['relay https://Relay.Example.com:443/ -']);
      expect(find.text('Relay address'), findsNothing);
      await tester.pump(const Duration(seconds: 4));
    });

    testWidgets('turning it off needs no key', (tester) async {
      final a = admin();
      await openRemote(tester, a);
      await tester.enterText(
        find.widgetWithText(TextField, 'Relay address'),
        'relay.other.example',
      );
      await tester.tap(find.text('Turn off'));
      await tester.pumpAndSettle();
      expect(a.sent, ['relay  -']);
      await tester.pump(const Duration(seconds: 4));
    });
  });
}
