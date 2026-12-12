import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// "Save data": live video uses each camera's small stream everywhere,
/// even full screen. For phones on mobile data, or a slow link to the
/// site. Kept on this device.
class DataSaver extends ValueNotifier<bool> {
  DataSaver() : super(false);

  static const _key = 'live.data_saver';

  Future<void> load() async {
    final p = await SharedPreferences.getInstance();
    value = p.getBool(_key) ?? false;
  }

  Future<void> set(bool on) async {
    value = on;
    final p = await SharedPreferences.getInstance();
    await p.setBool(_key, on);
  }
}

/// The app's one data saver switch.
final dataSaver = DataSaver();
