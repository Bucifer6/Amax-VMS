import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// How wide the Live page's camera list is, in logical pixels, as the user
/// last set it with the splitter. Kept on this device.
class CameraListWidth extends ValueNotifier<double> {
  CameraListWidth() : super(standard);

  /// The width before the user changes it, and after a double-click on
  /// the splitter.
  static const standard = 256.0;

  /// The narrowest the list goes.
  static const least = 200.0;

  /// The widest the list goes, in a window wide enough.
  static const most = 480.0;

  /// How far one arrow key press moves the splitter.
  static const step = 16.0;

  static const _key = 'live.camera_list_width';

  /// The widest the list may be in a window [window] wide: the smaller
  /// of [most] and 40% of the window, but never under [least].
  static double widest(double window) =>
      math.max(least, math.min(most, window * 0.4));

  /// [width] kept between [least] and [widest] for a window [window] wide.
  static double fit(double width, double window) =>
      width.clamp(least, widest(window)).roundToDouble();

  Future<void> load() async {
    final p = await SharedPreferences.getInstance();
    final saved = p.getDouble(_key);
    value = saved == null || !saved.isFinite
        ? standard
        : saved.clamp(least, most).toDouble();
  }

  Future<void> set(double width) async {
    value = width.clamp(least, most).toDouble();
    final p = await SharedPreferences.getInstance();
    await p.setDouble(_key, value);
  }
}

/// The app's one camera list width.
final cameraListWidth = CameraListWidth();
