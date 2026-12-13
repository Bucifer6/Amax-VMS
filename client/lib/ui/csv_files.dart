import 'dart:io';

import 'package:path_provider/path_provider.dart';

import '../api/client.dart' show CsvFile;
import 'file_dialogs.dart';

/// Saves a CSV file and returns where it went, or null when the person
/// cancelled.
typedef CsvSaver = Future<String?> Function(CsvFile file);

/// Saves a CSV file where the person picks, or on phones and tablets into
/// the app's documents, as reports are.
Future<String?> saveCsvFile(CsvFile file) async {
  String? path;
  if (Platform.isAndroid || Platform.isIOS) {
    final dir = await getApplicationDocumentsDirectory();
    path = '${dir.path}/${file.fileName}';
  } else {
    final loc = await getSaveLocation(
      suggestedName: file.fileName,
      acceptedTypeGroups: const [
        XTypeGroup(label: 'CSV file', extensions: ['csv']),
      ],
    );
    path = loc?.path;
  }
  if (path == null) return null;
  await File(path).writeAsBytes(file.bytes, flush: true);
  return path;
}
