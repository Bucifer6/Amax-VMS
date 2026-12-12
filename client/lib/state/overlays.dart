import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Whether analytics outlines (people, vehicles, what moved) are drawn
/// over live video: on or off for the whole app in Settings, and changed
/// for single cameras from their tiles. Kept on this device.
class OverlayPrefs extends ChangeNotifier {
  OverlayPrefs._();

  /// The app's one set of choices; [load] it at start.
  static final instance = OverlayPrefs._();

  static const _key = 'live.analytics_boxes';
  static const _onKey = 'live.analytics_boxes.on';
  static const _offKey = 'live.analytics_boxes.off';

  bool _boxes = true;
  Set<int> _on = {}, _off = {};

  /// The app-wide setting.
  bool get boxes => _boxes;

  Future<void> load() async {
    final p = await SharedPreferences.getInstance();
    _boxes = p.getBool(_key) ?? true;
    _on = {...?p.getStringList(_onKey)?.map(int.tryParse).nonNulls};
    _off = {...?p.getStringList(_offKey)?.map(int.tryParse).nonNulls};
    notifyListeners();
  }

  Future<void> _save() async {
    final p = await SharedPreferences.getInstance();
    await p.setBool(_key, _boxes);
    await p.setStringList(_onKey, [for (final i in _on) '$i']);
    await p.setStringList(_offKey, [for (final i in _off) '$i']);
  }

  /// Turns outlines on or off everywhere, forgetting single cameras'
  /// choices.
  Future<void> setBoxes(bool on) async {
    _boxes = on;
    _on.clear();
    _off.clear();
    notifyListeners();
    await _save();
  }

  /// Whether a camera's video shows outlines.
  bool showsBoxes(int cameraId) =>
      _on.contains(cameraId) || (_boxes && !_off.contains(cameraId));

  /// Flips one camera's outlines, against the app-wide setting.
  Future<void> toggleBoxes(int cameraId) async {
    final now = showsBoxes(cameraId);
    _on.remove(cameraId);
    _off.remove(cameraId);
    if (now == _boxes) (now ? _off : _on).add(cameraId);
    notifyListeners();
    await _save();
  }
}
