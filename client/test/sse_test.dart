import 'dart:convert';

import 'package:amax_vms/api/sse.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('parses events, skipping comments, across chunk boundaries', () async {
    const text =
        ': connected\n\n'
        'id: a1\nevent: camera.offline\ndata: {"type":"camera.offline"}\n\n'
        ': ping\n\n'
        'event: two\ndata: line 1\ndata: line 2\n\n';
    final bytes = utf8.encode(text);
    // Split mid-line to check that parsing doesn't depend on chunking.
    final chunks = Stream.fromIterable([
      bytes.sublist(0, 30),
      bytes.sublist(30),
    ]);
    final got = await parseSse(chunks).toList();
    expect(got, hasLength(2));
    expect(got[0].event, 'camera.offline');
    expect(got[0].id, 'a1');
    expect(got[0].data, '{"type":"camera.offline"}');
    expect(got[1].data, 'line 1\nline 2');
  });
}
