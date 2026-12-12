import 'dart:io';

import 'package:file_selector/file_selector.dart' as fs;
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

export 'package:file_selector/file_selector.dart'
    show FileSaveLocation, XFile, XTypeGroup;

/// File open and save dialogs.
///
/// On Windows the app's own runner shows the dialog on a thread of its
/// own (see windows/runner/file_dialog.cpp). file_selector shows it on
/// the thread that also runs the app, and on John's PC that froze the
/// whole app ("Not Responding") with no dialog to be seen. Elsewhere,
/// and on a runner without the channel, file_selector is used.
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
