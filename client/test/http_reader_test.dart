import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/http_reader.dart';
import 'package:amax_vms/screens/playback.dart';
import 'package:amax_vms/ui/file_dialogs.dart';
import 'package:flutter_test/flutter_test.dart';

/// Reads [answer] in pieces of [piece] bytes; returns the reader, the
/// body and whether it ended whole when the connection closed.
(HttpResponseReader, String, bool) read(String answer, int piece) {
  final body = <int>[];
  var heads = 0;
  final r = HttpResponseReader(onHead: (_, _) => heads++, onBody: body.addAll);
  final bytes = latin1.encode(answer);
  for (var i = 0; i < bytes.length; i += piece) {
    r.add(
      bytes.sublist(i, i + piece > bytes.length ? bytes.length : i + piece),
    );
  }
  final whole = r.close();
  expect(heads, r.headed ? 1 : 0);
  return (r, latin1.decode(body), whole);
}

void main() {
  const chunked =
      'HTTP/1.1 200 OK\r\n'
      'Content-Type: video/mp4\r\n'
      'Trailer: Amax-Sha256, Amax-Bytes\r\n'
      'Transfer-Encoding: chunked\r\n'
      '\r\n'
      '4;ext=1\r\nclip\r\n'
      'A\r\n-bytes-end\r\n'
      '0\r\n'
      'Amax-Sha256: abc\r\n'
      'Amax-Bytes: 14\r\n'
      '\r\n';

  test('a chunked answer with trailers, in pieces of any size', () {
    for (final piece in [1, 2, 3, 7, 64, 4096]) {
      final (r, body, whole) = read(chunked, piece);
      expect(r.status, 200, reason: 'pieces of $piece');
      expect(r.chunked, isTrue);
      expect(body, 'clip-bytes-end');
      expect(whole, isTrue);
      expect(r.headers['trailer'], 'Amax-Sha256, Amax-Bytes');
      expect(r.trailers, {'amax-sha256': 'abc', 'amax-bytes': '14'});
    }
  });

  test('an answer that breaks off is not whole', () {
    final cut = chunked.substring(0, chunked.indexOf('0\r\n'));
    final (r, body, whole) = read(cut, 5);
    expect(body, 'clip-bytes-end');
    expect(whole, isFalse);
    expect(r.trailers, isEmpty);
    final (_, short, whole2) = read(
      'HTTP/1.1 200 OK\r\nContent-Length: 20\r\n\r\nonly ten b',
      3,
    );
    expect(short, 'only ten b');
    expect(whole2, isFalse);
    final (none, _, whole3) = read('HTTP/1.1 200 OK\r\nContent-Le', 4);
    expect(none.headed, isFalse);
    expect(whole3, isFalse);
  });

  test('a length, or the connection closing, ends the body', () {
    final (r, body, whole) = read(
      'HTTP/1.1 100 Continue\r\n\r\n'
      'HTTP/1.1 404 Not Found\r\nContent-Length: 5\r\n\r\nnope!ignored',
      2,
    );
    expect(r.status, 404);
    expect(body, 'nope!');
    expect(whole, isTrue);
    final (_, rest, whole2) = read(
      'HTTP/1.1 200 OK\r\nX-A: 1\r\nX-A: 2\r\n\r\nto the end',
      4,
    );
    expect(rest, 'to the end');
    expect(whole2, isTrue);
  });

  test('what is not HTTP is refused', () {
    expect(
      () => read('SSH-2.0-OpenSSH\r\n\r\n', 64),
      throwsA(isA<FormatException>()),
    );
    expect(
      () => read(
        'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n',
        64,
      ),
      throwsA(isA<FormatException>()),
    );
    expect(
      () => read(
        'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n2\r\nabc\r\n',
        64,
      ),
      throwsA(isA<FormatException>()),
    );
    expect(
      () => read('HTTP/1.1 200 OK\r\nX: ${'a' * 20000}', 1000),
      throwsA(isA<FormatException>()),
    );
  });

  group('the saved clip', () {
    late Directory dir;
    setUp(() => dir = Directory.systemTemp.createTempSync('clip'));
    tearDown(() => dir.deleteSync(recursive: true));

    test('must hold every byte that arrived', () async {
      final f = File('${dir.path}/clip.mp4')..writeAsBytesSync([1, 2, 3]);
      expect(await checkSavedClip(f, 3), isNull);
      expect(
        (await checkSavedClip(f, 10))?.message,
        'Only 3 of the clip’s 10 bytes were saved. Check that the disk has '
        'room.',
      );
      expect(
        await checkSavedClip(File('${dir.path}/gone.mp4'), 3),
        isA<ExportIncomplete>(),
      );
    });
  });

  test('a save that fails after a whole export says so', () {
    expect(
      saveFailure(const SaveFailed('The phone is out of space.')),
      'The whole clip was exported, but it could not be saved where you '
      'chose: The phone is out of space.\n\nNothing was left there. Try '
      'the export again, or choose another place.',
    );
  });

  test('a failed export says the part saved was deleted', () {
    const broke = ExportIncomplete(
      'The connection broke before the whole clip arrived.',
    );
    expect(
      exportFailure(broke, saved: 4096),
      'The connection broke before the whole clip arrived.\n\n'
      'The part already saved was deleted, so it can’t be taken for the '
      'whole clip. Try the export again.',
    );
    expect(exportFailure(broke, saved: 0), contains('Try the export again.'));
    expect(
      exportFailure(
        const ApiException(404, 'nothing was recorded in that time'),
        saved: 0,
      ),
      'nothing was recorded in that time',
    );
  });
}
