import 'dart:async';
import 'dart:convert';

/// One Server-Sent Event: its type and data.
class SseMessage {
  const SseMessage({required this.event, required this.data, this.id = ''});

  final String event;
  final String data;
  final String id;
}

/// Turns a byte stream in text/event-stream format into messages.
/// Comment lines (starting with ':') are keep-alives and are skipped.
///
/// Cancelling the messages cancels the bytes at once, so a connection
/// read this way closes when its reader stops, even while nothing comes.
Stream<SseMessage> parseSse(Stream<List<int>> bytes) {
  var event = 'message';
  var id = '';
  final data = <String>[];
  return const LineSplitter()
      .bind(utf8.decoder.bind(bytes))
      .transform(
        StreamTransformer<String, SseMessage>.fromHandlers(
          handleData: (line, sink) {
            if (line.isEmpty) {
              if (data.isNotEmpty) {
                sink.add(
                  SseMessage(event: event, data: data.join('\n'), id: id),
                );
              }
              event = 'message';
              id = '';
              data.clear();
              return;
            }
            if (line.startsWith(':')) return;
            final colon = line.indexOf(':');
            final field = colon < 0 ? line : line.substring(0, colon);
            var value = colon < 0 ? '' : line.substring(colon + 1);
            if (value.startsWith(' ')) value = value.substring(1);
            switch (field) {
              case 'event':
                event = value;
              case 'data':
                data.add(value);
              case 'id':
                id = value;
            }
          },
        ),
      );
}
