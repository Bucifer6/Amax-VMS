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

    group('a clip, made in the app\'s cache first', () {
      late Directory cache;
      late Directory documents;
      setUp(() async {
        cache = await Directory.systemTemp.createTemp('cache');
        documents = await Directory.systemTemp.createTemp('documents');
      });
      tearDown(() async {
        await cache.delete(recursive: true);
        await documents.delete(recursive: true);
      });
      const name = 'Front-door_2026-12-01_09-30-00.mp4';

      /// A clip streamed into the cache, as the export does.
      Future<File> made() async {
        final file = await cacheFile(name, cache: () async => cache);
        await file.writeAsBytes(List.filled(4096, 7), flush: true);
        return file;
      }

      Future<String?> save(File file) => saveCachedFile(
        file,
        name,
        mimeType: 'video/mp4',
        documents: () async => documents,
      );

      test('Android copies it from the cache to where the person picks, '
          'and the cache copy goes', () async {
        final file = await made();
        expect(file.path, startsWith(cache.path));
        var there = false;
        final calls = answerSaves((call) {
          there = File((call.arguments as Map)['path'] as String).existsSync();
          return name;
        });
        expect(await save(file), name);
        final call = calls.single;
        expect(call.method, 'saveFile');
        expect(call.arguments, {
          'path': file.path,
          'name': name,
          'mime': 'video/mp4',
        });
        expect(there, isTrue, reason: 'Android reads the file while it saves');
        expect(file.existsSync(), isFalse);
      });

      test('cancelling the Save dialog keeps nothing', () async {
        final file = await made();
        answerSaves((call) => null);
        expect(await save(file), isNull);
        expect(file.existsSync(), isFalse);
        expect(documents.listSync(), isEmpty);
      });

      test('a clip Android could not write says why, and the cache copy '
          'goes', () async {
        final file = await made();
        answerSaves(
          (call) => throw PlatformException(
            code: 'write_failed',
            message: 'No space left on device',
          ),
        );
        await expectLater(
          save(file),
          throwsA(
            isA<SaveFailed>().having(
              (e) => '$e',
              'text',
              'No space left on device',
            ),
          ),
        );
        expect(file.existsSync(), isFalse);
      });

      test(
        'a runner without the dialog keeps it in the app\'s documents',
        () async {
          final file = await made();
          answerSaves(null);
          final first = await save(file);
          expect(first, '${documents.path}/$name');
          expect(File(first!).lengthSync(), 4096);
          expect(file.existsSync(), isFalse);
          final second = await save(await made());
          expect(
            second,
            '${documents.path}/Front-door_2026-12-01_09-30-00 (2).mp4',
          );
          expect(cache.listSync(), isEmpty);
        },
      );

      test(
        'two clips of the same name made at once don\'t share a file',
        () async {
          final first = await cacheFile(name, cache: () async => cache);
          final second = await cacheFile(name, cache: () async => cache);
          expect(first.path, isNot(second.path));
        },
      );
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
