import 'dart:io';

import 'package:file_selector/file_selector.dart' as fs;
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:path_provider/path_provider.dart';

export 'package:file_selector/file_selector.dart'
    show FileSaveLocation, XFile, XTypeGroup;

/// File open and save dialogs.
///
/// On Windows the app's own runner shows the dialog on a thread of its
/// own (see windows/runner/file_dialog.cpp). file_selector shows it on
/// the thread that also runs the app, and on John's PC that froze the
/// whole app ("Not Responding") with no dialog to be seen. Elsewhere,
/// and on a runner without the channel, file_selector is used. On
/// Android, which file_selector can't save with, the app's activity
/// shows Android's own Save dialog (see MainActivity.kt).
const _channel = MethodChannel('amax/file_dialog');

bool get _useOwn => !kIsWeb && Platform.isWindows;

Map<String, Object?> _args(
  List<fs.XTypeGroup> groups, {
  String? suggestedName,
}) => {
  'groups': [
    for (final g in groups)
      {
        'label': g.label ?? 'Files',
        'extensions': [...?g.extensions],
      },
  ],
  'suggestedName': ?suggestedName,
};

/// Asks for one file to open; null when the person cancels.
Future<fs.XFile?> openFile({
  List<fs.XTypeGroup> acceptedTypeGroups = const [],
}) async {
  if (_useOwn) {
    try {
      final path = await _channel.invokeMethod<String>(
        'open',
        _args(acceptedTypeGroups),
      );
      return path == null ? null : fs.XFile(path);
    } on MissingPluginException {
      // Older runner: fall through.
    }
  }
  return fs.openFile(acceptedTypeGroups: acceptedTypeGroups);
}

/// Asks where to save a file; null when the person cancels.
Future<fs.FileSaveLocation?> getSaveLocation({
  List<fs.XTypeGroup> acceptedTypeGroups = const [],
  String? suggestedName,
}) async {
  if (_useOwn) {
    try {
      final path = await _channel.invokeMethod<String>(
        'save',
        _args(acceptedTypeGroups, suggestedName: suggestedName),
      );
      return path == null ? null : fs.FileSaveLocation(path);
    } on MissingPluginException {
      // Older runner: fall through.
    }
  }
  return fs.getSaveLocation(
    acceptedTypeGroups: acceptedTypeGroups,
    suggestedName: suggestedName,
  );
}

/// Saves [bytes], a file the app made, as [name]. Desktops ask where with
/// the save dialog, offering [type]. Android shows its own Save dialog
/// for [mimeType], so the file goes in Downloads or another folder the
/// person picks, where a file manager can open and share it. iPhones and
/// iPads, and an Android runner without that dialog, keep it in the
/// app's documents (which the Files app shows on iOS), with a number
/// added rather than replace an earlier file of that name.
///
/// Returns where it went (on Android, the file's name there), or null
/// when the person cancelled. [documents] finds the app's documents.
Future<String?> saveMadeFile(
  String name,
  Uint8List bytes, {
  required String mimeType,
  required fs.XTypeGroup type,
  Future<Directory> Function() documents = getApplicationDocumentsDirectory,
}) async {
  final platform = defaultTargetPlatform;
  if (platform == TargetPlatform.android) {
    try {
      return await _channel.invokeMethod<String>('saveBytes', {
        'name': name,
        'mime': mimeType,
        'bytes': bytes,
      });
    } on MissingPluginException {
      // An older runner: in the app's documents, as before.
    } on PlatformException catch (e) {
      throw SaveFailed(e.message ?? 'The file could not be saved.');
    }
  }
  final String? path;
  if (platform == TargetPlatform.android || platform == TargetPlatform.iOS) {
    path = freePath((await documents()).path, name);
  } else {
    final loc = await getSaveLocation(
      suggestedName: name,
      acceptedTypeGroups: [type],
    );
    path = loc?.path;
  }
  if (path == null) return null;
  await File(path).writeAsBytes(bytes, flush: true);
  return path;
}

/// Why Android could not save a file, in words to show.
class SaveFailed implements Exception {
  const SaveFailed(this.message);
  final String message;

  @override
  String toString() => message;
}

/// A path in [dir] for [name] that no file has yet: the name itself, or
/// the name with " (2)", " (3)" and so on before its extension.
String freePath(String dir, String name) {
  final dot = name.lastIndexOf('.');
  final stem = dot > 0 ? name.substring(0, dot) : name;
  final ext = dot > 0 ? name.substring(dot) : '';
  var path = '$dir/$name';
  for (var n = 2; File(path).existsSync(); n++) {
    path = '$dir/$stem ($n)$ext';
  }
  return path;
}
