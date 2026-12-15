import '../api/client.dart' show CsvFile;
import 'file_dialogs.dart';

/// Saves a CSV file and returns where it went, or null when the person
/// cancelled.
typedef CsvSaver = Future<String?> Function(CsvFile file);

/// Saves a CSV file where the person picks (see [saveMadeFile]).
Future<String?> saveCsvFile(CsvFile file) => saveMadeFile(
  file.fileName,
  file.bytes,
  mimeType: 'text/csv',
  type: const XTypeGroup(label: 'CSV file', extensions: ['csv']),
);
