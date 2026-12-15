import 'dart:io';

import 'package:amax_vms/ui/csv_files.dart';
import 'package:amax_vms/ui/file_dialogs.dart';
import 'package:amax_vms/ui/incident_dialogs.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

const channel = MethodChannel('amax/file_dialog');

/// Answers the app's file dialog channel as MainActivity does, with
/// [answer], noting each call; null leaves the channel unanswered, as on
/// a runner without it.
List<MethodCall> answerSaves(Object? Function(MethodCall call)? answer) {
  final calls = <MethodCall>[];
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .setMockMethodCallHandler(
        channel,
        answer == null
            ? null
            : (call) async {
                calls.add(call);
                return answer(call);
              },
      );
  addTearDown(
    () => TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, null),
  );
  return calls;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  final csv = (
    fileName: 'alarms-2026-12-01-to-2026-12-03.csv',
    bytes: Uint8List.fromList('id,started\n1,2026-12-01\n'.codeUnits),
    truncated: false,
  );

  group('on Android', () {
    setUp(() => debugDefaultTargetPlatformOverride = TargetPlatform.android);
    tearDown(() => debugDefaultTargetPlatformOverride = null);

    test('a CSV goes where the person picks in the Save dialog', () async {
      final calls = answerSaves((call) => 'alarms (1).csv');
      expect(await saveCsvFile(csv), 'alarms (1).csv');
      final call = calls.single;
      expect(call.method, 'saveBytes');
      final args = call.arguments as Map;
      expect(args['name'], csv.fileName);
      expect(args['mime'], 'text/csv');
      expect(args['bytes'], isA<Uint8List>());
      expect(args['bytes'], csv.bytes);
    });

    test('an incident report is offered as a web page', () async {
      final calls = answerSaves((call) => 'incident-12.html');
      final saved = await saveIncidentReport((
        fileName: 'incident-12.html',
        html: Uint8List.fromList('<html></html>'.codeUnits),
      ));
      expect(saved, 'incident-12.html');
      expect((calls.single.arguments as Map)['mime'], 'text/html');
    });

    test('a file Android could not write says why', () async {
      answerSaves(
        (call) => throw PlatformException(
          code: 'write_failed',
          message: 'No space left on device',
        ),
      );
      await expectLater(
        saveCsvFile(csv),
        throwsA(
          isA<SaveFailed>().having(
            (e) => '$e',
            'text',
            'No space left on device',
          ),
        ),
      );
    });

    test('cancelling the Save dialog saves nothing', () async {
      answerSaves((call) => null);
      expect(await saveCsvFile(csv), isNull);
    });

    test('a runner without the dialog keeps it in the app, numbered so an '
        'earlier one stays', () async {
      answerSaves(null);
      final dir = await Directory.systemTemp.createTemp('saves');
      addTearDown(() => dir.delete(recursive: true));
      Future<String?> save(Uint8List bytes) => saveMadeFile(
        csv.fileName,
        bytes,
        mimeType: 'text/csv',
        type: const XTypeGroup(label: 'CSV file', extensions: ['csv']),
        documents: () async => dir,
      );
      final first = await save(csv.bytes);
      final second = await save(Uint8List.fromList('later'.codeUnits));
      expect(first, '${dir.path}/${csv.fileName}');
      expect(second, '${dir.path}/alarms-2026-12-01-to-2026-12-03 (2).csv');
      expect(File(first!).readAsStringSync(), startsWith('id,started'));
      expect(File(second!).readAsStringSync(), 'later');
    });
  });

  test('a name already taken gets the next free number', () async {
    final dir = await Directory.systemTemp.createTemp('names');
    addTearDown(() => dir.delete(recursive: true));
    expect(freePath(dir.path, 'audit.csv'), '${dir.path}/audit.csv');
    File('${dir.path}/audit.csv').writeAsStringSync('');
    File('${dir.path}/audit (2).csv').writeAsStringSync('');
    expect(freePath(dir.path, 'audit.csv'), '${dir.path}/audit (3).csv');
    File('${dir.path}/report').writeAsStringSync('');
    expect(freePath(dir.path, 'report'), '${dir.path}/report (2)');
    File('${dir.path}/.notes').writeAsStringSync('');
    expect(freePath(dir.path, '.notes'), '${dir.path}/.notes (2)');
  });
}
