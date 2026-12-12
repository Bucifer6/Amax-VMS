import 'board.dart';

/// Cameras that share a group, for the camera list.
class CameraGroup {
  const CameraGroup(this.path, this.tiles);

  /// "Head office/Car park", or empty for cameras in no group. Signed in
  /// to several servers, the server's name comes first.
  final String path;
  final List<CameraTile> tiles;

  /// The path as people read it: "Head office › Car park".
  String get label =>
      path.isEmpty ? 'Other cameras' : path.split('/').join(' \u203A ');
}

/// Sorts cameras into their groups: groups by path, then cameras by name,
/// with cameras in no group last. Cameras from several servers are
/// grouped under their server's name first.
List<CameraGroup> groupTiles(Iterable<CameraTile> tiles) {
  final by = <String, List<CameraTile>>{};
  for (final t in tiles) {
    by.putIfAbsent(treePath(t.camera.site, t.camera.group), () => []).add(t);
  }
  int cmp(String a, String b) => a.toLowerCase().compareTo(b.toLowerCase());
  final keys = by.keys.toList()
    ..sort((a, b) {
      if (a.isEmpty != b.isEmpty) return a.isEmpty ? 1 : -1;
      return cmp(a, b);
    });
  return [
    for (final k in keys)
      CameraGroup(k, by[k]!..sort((a, b) => cmp(a.name, b.name))),
  ];
}

/// Every group path in use, for suggestions when moving a camera.
List<String> groupPaths(Iterable<CameraTile> tiles) {
  final set = <String>{};
  for (final t in tiles) {
    final parts = t.camera.group.split('/');
    for (var i = 1; i <= parts.length; i++) {
      final p = parts.take(i).join('/');
      if (p.isNotEmpty) set.add(p);
    }
  }
  return set.toList()
    ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
}

/// Where a camera sits in the camera tree: its group, under its server's
/// name when it has one ("Head office/Car park").
String treePath(String site, String group) {
  final s = site.replaceAll('/', '-').trim();
  if (s.isEmpty) return group;
  return group.isEmpty ? s : '$s/$group';
}
