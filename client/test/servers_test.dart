import 'dart:async';
import 'dart:ui' show AppExitResponse;

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/servers.dart';
import 'package:amax_vms/state/exit_sign_out.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/sessions.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Signs in with password "right"; 10.0.0.9 has an untrusted certificate.
class FakeClient extends ApiClient {
  FakeClient(super.base, {super.pinnedFingerprint});

  @override
  Future<User> login(String username, String password, {String? code}) async {
    if (base.host == '10.0.0.9') {
      throw const UntrustedCertificate('ab', changed: false);
    }
    if (password != 'right') {
      throw const ApiException(401, 'wrong username or password');
    }
    return User(id: 1, username: username, role: 'admin');
  }

  /// The servers signed out of, by address.
  static final loggedOut = <String>[];

  /// 10.0.0.3 never answers a sign-out.
  @override
  Future<void> logout() {
    loggedOut.add(base.host);
    if (base.host == '10.0.0.3') return Completer<void>().future;
    return Future.value();
  }
}

Sessions sessions(List<ServerEntry> servers) => Sessions(
  ServerBook(servers),
  clientFactory: (base, fp) => FakeClient(base, pinnedFingerprint: fp),
  persist: false,
);

void main() {
  test('slots are never reused, even after a removal', () {
    final book = ServerBook();
    final a = book.add(address: '10.0.0.1');
    final b = book.add(address: '10.0.0.2');
    book.remove(b.slot);
    final c = book.add(address: '10.0.0.3');
    expect([a.slot, b.slot, c.slot], [0, 1, 2]);
    final again = ServerBook.decode(book.encode());
    expect(again.add(address: 'x').slot, 3);
    expect(again.byAddress('10.0.0.3')?.slot, 2);
  });

  test('an older single saved server becomes the first entry', () async {
    SharedPreferences.setMockInitialValues({
      'server.address': '10.0.0.5',
      'server.username': 'john',
      'server.fingerprint': 'ff',
    });
    final book = await ServerBook.load();
    expect(book.servers.single.address, '10.0.0.5');
    expect(book.servers.single.fingerprint, 'ff');
    expect(book.servers.single.slot, 0);
    book.add(address: '10.0.0.6', name: 'Depot');
    await book.save();
    final again = await ServerBook.load();
    expect(again.servers.map((e) => e.label), ['10.0.0.5', 'Depot']);
  });

  test('sign in to all uses one password and says which need more', () async {
    final s = sessions(const [
      ServerEntry(slot: 0, address: '10.0.0.1', fingerprint: 'aa'),
      ServerEntry(slot: 1, address: '10.0.0.2', fingerprint: 'bb'),
      ServerEntry(slot: 2, address: '10.0.0.9'),
    ]);
    final failed = await s.signInAll('john', 'right');
    expect(s.signedIn.map((x) => x.entry.slot), [0, 1]);
    expect(s.signedIn.first.entry.username, 'john');
    expect(failed.keys, [2]);
    expect(failed[2], contains('on its own'));
    await s.signOut(0);
    expect(s.signedIn.map((x) => x.entry.slot), [1]);
  });

  test('a sign-in that ends signs out of that server only', () async {
    final s = sessions(const [
      ServerEntry(slot: 0, name: 'Head office', address: '10.0.0.1'),
      ServerEntry(slot: 1, name: 'Depot', address: '10.0.0.2'),
    ]);
    await s.signInAll('john', 'right');
    final depot = s.session(1)!.client;
    var changes = 0;
    s.addListener(() => changes++);
    depot.markSessionEnded();
    await Future<void>.delayed(Duration.zero);
    expect(s.signedIn.map((x) => x.entry.slot), [0]);
    expect(s.ended?.label, 'Depot');
    expect(changes, greaterThan(0));
  });

  test(
    'closing the app signs out of every server without waiting long',
    () async {
      FakeClient.loggedOut.clear();
      final s = sessions(const [
        ServerEntry(slot: 0, address: '10.0.0.1'),
        ServerEntry(slot: 1, address: '10.0.0.3'),
      ]);
      await s.signInAll('john', 'right');
      final took = Stopwatch()..start();
      await s.endAllOnExit(timeout: const Duration(milliseconds: 50));
      expect(took.elapsed, lessThan(const Duration(seconds: 2)));
      expect(FakeClient.loggedOut, unorderedEquals(['10.0.0.1', '10.0.0.3']));
      // Nothing else changes: the app is going away.
      expect(s.signedIn, hasLength(2));
      FakeClient.loggedOut.clear();
      await sessions(const []).endAllOnExit();
      expect(FakeClient.loggedOut, isEmpty);
    },
  );

  testWidgets('the app signs out when its window is closed', (tester) async {
    FakeClient.loggedOut.clear();
    final s = sessions(const [
      ServerEntry(slot: 0, address: '10.0.0.1'),
      ServerEntry(slot: 1, address: '10.0.0.2'),
    ]);
    await s.signInAll('john', 'right');
    await tester.pumpWidget(
      SignOutOnExit(sessions: s, child: const SizedBox()),
    );
    final answer = await tester.binding.handleRequestAppExit();
    expect(answer, AppExitResponse.exit);
    expect(FakeClient.loggedOut, unorderedEquals(['10.0.0.1', '10.0.0.2']));
  });

  testWidgets('the server list signs in to all and opens them together', (
    tester,
  ) async {
    final s = sessions(const [
      ServerEntry(slot: 0, name: 'Head office', address: '10.0.0.1'),
      ServerEntry(slot: 1, name: 'Depot', address: '10.0.0.2'),
    ]);
    var opened = 0;
    await tester.pumpWidget(
      MaterialApp(
        home: ServersScreen(sessions: s, onOpen: () => opened++),
      ),
    );
    expect(find.text('Sign in to all servers'), findsOneWidget);
    expect(find.text('Head office'), findsOneWidget);
    await tester.enterText(find.byKey(const Key('all-username')), 'john');
    await tester.enterText(find.byKey(const Key('all-password')), 'wrong');
    await tester.tap(find.byKey(const Key('sign-in-all')));
    await tester.pumpAndSettle();
    expect(find.textContaining('wrong username or password'), findsNWidgets(2));
    expect(opened, 0);
    await tester.enterText(find.byKey(const Key('all-password')), 'right');
    await tester.tap(find.byKey(const Key('sign-in-all')));
    await tester.pumpAndSettle();
    expect(opened, 1);
    expect(find.textContaining('Signed in as john (admin)'), findsNWidgets(2));
    expect(find.text('Open 2 servers together'), findsOneWidget);
  });

  testWidgets('renaming a server changes the name it is listed under', (
    tester,
  ) async {
    final s = sessions(const [
      ServerEntry(slot: 0, address: '10.0.0.1'),
      ServerEntry(slot: 4, address: '10.0.0.2'),
    ]);
    await tester.pumpWidget(MaterialApp(home: ServersScreen(sessions: s)));
    await tester.tap(find.byKey(const ValueKey('menu-4')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Rename'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const Key('server-name')), 'Depot');
    await tester.tap(find.byKey(const Key('save-name')));
    await tester.pumpAndSettle();
    expect(find.text('Depot'), findsOneWidget);
    expect(s.book.bySlot(4)?.name, 'Depot');
  });
}
