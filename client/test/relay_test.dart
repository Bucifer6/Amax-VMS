import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('relay addresses', () {
    final a = RelayAddress.parse(' relay.example.com/3F0A9C2E7D4B51A8E6C0 ')!;
    expect(a.host, 'relay.example.com');
    expect(a.port, 443);
    expect(a.siteId, '3f0a9c2e7d4b51a8e6c0');
    expect(a.matches('3f0a9c2e7d4b51a8e6c0ffff'), isTrue);
    expect(a.matches('3f0a9c2e7d4b51a8e6c1ffff'), isFalse);
    final b = RelayAddress.parse(
      'https://relay.example.com:8443/3f0a9c2e7d4b51a8e6c0/',
    )!;
    expect(b.port, 8443);
    for (final bad in [
      '192.168.1.10',
      'vms.local:7443',
      'relay.example.com/short',
      '/3f0a9c2e7d4b51a8e6c0',
    ]) {
      expect(RelayAddress.parse(bad), isNull, reason: bad);
    }
  });

  // An end-to-end check against a running relay and server, for a
  // developer: RELAY_E2E=host:port/site RELAY_CA=relay-cert.pem
  // RELAY_TOKEN=<session token> flutter test test/relay_test.dart
  test(
    'a server answers through a relay',
    () async {
      final env = Platform.environment;
      final ctx = SecurityContext()..setTrustedCertificates(env['RELAY_CA']!);
      final tunnel = await RelayTunnel.open(
        RelayAddress.parse(env['RELAY_E2E']!)!,
        context: ctx,
      );
      final client = ApiClient(tunnel.base, tunnel: tunnel)
        ..token = env['RELAY_TOKEN'];
      try {
        final status = await client.status();
        expect(status.available, isA<bool>());
        final media = await client.mediaInfo();
        expect(media.webrtcPort, tunnel.port('webrtc'));
      } finally {
        client.close();
      }
    },
    skip: Platform.environment['RELAY_E2E'] == null
        ? 'set RELAY_E2E to run'
        : false,
  );
}
