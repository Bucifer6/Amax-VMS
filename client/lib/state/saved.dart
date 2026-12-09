import 'package:shared_preferences/shared_preferences.dart';

/// What the app remembers between runs: the last server, its trusted
/// certificate fingerprint and the username. Passwords and session tokens
/// are never saved.
class SavedServer {
  const SavedServer({this.address = '', this.fingerprint, this.username = ''});

  final String address;
  final String? fingerprint;
  final String username;

  static Future<SavedServer> load() async {
    final p = await SharedPreferences.getInstance();
    return SavedServer(
      address: p.getString('server.address') ?? '',
      fingerprint: p.getString('server.fingerprint'),
      username: p.getString('server.username') ?? '',
    );
  }

  Future<void> save() async {
    final p = await SharedPreferences.getInstance();
    await p.setString('server.address', address);
    await p.setString('server.username', username);
    if (fingerprint == null) {
      await p.remove('server.fingerprint');
    } else {
      await p.setString('server.fingerprint', fingerprint!);
    }
  }
}
