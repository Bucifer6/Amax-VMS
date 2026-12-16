import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// How live tiles show a camera's picture on this device: the whole
/// picture with black bars (false, the default, as the site's old system
/// does), or filling the tile with the edges of the picture cut off
/// (true). A tile can choose otherwise for itself (see CameraView.fills).
class TileFit extends ValueNotifier<bool> {
  TileFit() : super(false);

  static const _key = 'live.tiles_fill';

  Future<void> load() async {
    final p = await SharedPreferences.getInstance();
    value = p.getBool(_key) ?? false;
  }

  Future<void> set(bool fill) async {
    value = fill;
    final p = await SharedPreferences.getInstance();
    await p.setBool(_key, fill);
  }

  /// The words for the choice, as Settings shows it.
  static String label(bool fill) => fill
      ? 'Fill the tile (crop the edges)'
      : 'Show the whole picture (black bars)';
}

/// The app's one choice of how live tiles show the picture.
final tileFit = TileFit();
