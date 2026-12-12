import 'dart:ui';

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/windows/monitors.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

void main() {
  test('a new window is told its view and the signed-in servers', () {
    const args = MonitorArgs(
      id: 'w1',
      view: 'Car parks',
      servers: [
        MonitorTicket(
          entry: ServerEntry(
            slot: 2,
            name: 'Depot',
            address: '10.0.0.2',
            fingerprint: 'ab',
          ),
          token: 't0k',
          user: User(id: 3, username: 'john', role: 'operator'),
        ),
      ],
    );
    final back = MonitorArgs.decode(args.encode())!;
    expect(back.id, 'w1');
    expect(back.view, 'Car parks');
    final t = back.servers.single;
    expect(t.entry.slot, 2);
    expect(t.entry.label, 'Depot');
    expect(t.entry.fingerprint, 'ab');
    expect(t.token, 't0k');
    expect(t.user.role, 'operator');
  });

  test('the main window has no monitor arguments', () {
    expect(MonitorArgs.decode(''), isNull);
    expect(MonitorArgs.decode('{"kind":"other"}'), isNull);
    expect(MonitorArgs.decode('not json'), isNull);
  });

  test('a window remembers where it was and what it showed', () async {
    SharedPreferences.setMockInitialValues({});
    await const MonitorPlace(id: 'a', view: 'Lobby').save();
    await const MonitorPlace(
      id: 'b',
      view: 'Yard',
      bounds: Rect.fromLTWH(1920, 0, 1920, 1080),
      fullScreen: true,
    ).save();
    final all = await MonitorPlace.all();
    expect(all.map((p) => p.id), unorderedEquals(['a', 'b']));
    final b = all.firstWhere((p) => p.id == 'b');
    expect(b.bounds, const Rect.fromLTWH(1920, 0, 1920, 1080));
    expect(b.fullScreen, isTrue);
    await b.forget();
    expect((await MonitorPlace.all()).single.view, 'Lobby');
  });
}
