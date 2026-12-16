import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

/// Takes the frame a live player shows now, as PNG bytes, or null when it
/// has none (still connecting, or the platform can't).
typedef FrameGrab = Future<Uint8List?> Function();

/// The live players inside one tile, so the tile's "Save picture" button
/// can take the frame on screen without knowing which player shows it.
class LiveFrames {
  final _grabs = <(Object, FrameGrab)>[];

  /// Adds [owner]'s player. The newest is asked first, as during a stream
  /// hand-over the new stream is the one on top.
  void register(Object owner, FrameGrab grab) {
    unregister(owner);
    _grabs.add((owner, grab));
  }

  void unregister(Object owner) => _grabs.removeWhere((g) => g.$1 == owner);

  /// The frame on screen, or null when no player in the tile has one.
  Future<Uint8List?> grab() async {
    for (final (_, grab) in _grabs.reversed.toList()) {
      try {
        final bytes = await grab();
        if (bytes != null && bytes.isNotEmpty) return bytes;
      } catch (_) {
        // This player can't give a frame: try the next, then the server.
      }
    }
    return null;
  }
}

/// Gives the live players below it one [LiveFrames] for the tile.
class LiveFramesScope extends StatefulWidget {
  const LiveFramesScope({super.key, required this.child});

  final Widget child;

  /// The tile's players, or null outside a tile.
  static LiveFrames? of(BuildContext context) =>
      context.getInheritedWidgetOfExactType<_LiveFramesInherited>()?.frames;

  @override
  State<LiveFramesScope> createState() => _LiveFramesScopeState();
}

class _LiveFramesScopeState extends State<LiveFramesScope> {
  final _frames = LiveFrames();

  @override
  Widget build(BuildContext context) =>
      _LiveFramesInherited(frames: _frames, child: widget.child);
}

class _LiveFramesInherited extends InheritedWidget {
  const _LiveFramesInherited({required this.frames, required super.child});

  final LiveFrames frames;

  @override
  bool updateShouldNotify(_LiveFramesInherited old) => frames != old.frames;
}
