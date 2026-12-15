import 'dart:convert';
import 'dart:math' as math;
import 'dart:typed_data';

/// Reads one HTTP/1.1 response from the bytes of a connection, trailers
/// included. Dart's HttpClient fails on a response with trailers, and an
/// exported clip's SHA-256 and length follow it as trailers.
class HttpResponseReader {
  HttpResponseReader({required this.onHead, required this.onBody});

  /// Called once, with the status and the headers (names in lower case).
  final void Function(int status, Map<String, String> headers) onHead;

  /// Called with each piece of the body, chunked encoding taken off.
  final void Function(List<int> bytes) onBody;

  /// The status, once the status line has come.
  int? status;

  /// The headers, names in lower case; repeated ones are joined by ", ".
  final headers = <String, String>{};

  /// The trailers after a chunked body, names in lower case.
  final trailers = <String, String>{};

  /// Whether the body arrived in chunks: only then does [done] prove it
  /// arrived whole, and only then can trailers follow it.
  bool get chunked => _chunked;

  /// Whether the whole response has been read.
  bool get done => _state == _State.done;

  /// Whether the status line and headers have been read.
  bool get headed => _headed;

  /// Longest status, header, chunk size or trailer line taken.
  static const maxLine = 16 * 1024;

  var _state = _State.head;
  var _headed = false;
  var _chunked = false;
  var _left = 0;
  final _line = BytesBuilder(copy: true);

  /// Takes the next bytes read. Throws [FormatException] when they are
  /// not an HTTP/1.1 response.
  void add(List<int> data) {
    var i = 0;
    while (i < data.length && _state != _State.done) {
      switch (_state) {
        case _State.chunk || _State.fixed || _State.toEnd:
          final take = _state == _State.toEnd
              ? data.length - i
              : math.min(_left, data.length - i);
          onBody(
            data is Uint8List
                ? Uint8List.sublistView(data, i, i + take)
                : data.sublist(i, i + take),
          );
          i += take;
          if (_state == _State.toEnd) break;
          _left -= take;
          if (_left == 0) {
            _state = _state == _State.chunk ? _State.chunkEnd : _State.done;
          }
        case _:
          final nl = data.indexOf(10, i);
          final end = nl < 0 ? data.length : nl;
          if (_line.length + end - i > maxLine) {
            throw const FormatException('An HTTP line is too long.');
          }
          _line.add(data.sublist(i, end));
          if (nl < 0) return;
          i = nl + 1;
          var line = latin1.decode(_line.takeBytes());
          if (line.endsWith('\r')) line = line.substring(0, line.length - 1);
          _takeLine(line);
      }
    }
  }

  /// The connection closed. Returns whether the whole response had come:
  /// false when it broke off part way.
  bool close() {
    if (_state == _State.toEnd) _state = _State.done;
    return done;
  }

  void _takeLine(String line) {
    switch (_state) {
      case _State.head when status == null:
        final parts = line.split(' ');
        final code = parts.length < 2 ? null : int.tryParse(parts[1]);
        if (!parts.first.startsWith('HTTP/1.') || code == null) {
          throw FormatException('Not an HTTP response: $line');
        }
        status = code;
      case _State.head when line.isEmpty:
        _endHead();
      case _State.head:
        _header(headers, line);
      case _State.size:
        final size = int.tryParse(line.split(';').first.trim(), radix: 16);
        if (size == null || size < 0) {
          throw FormatException('Not a chunk size: $line');
        }
        if (size == 0) {
          _state = _State.trailer;
        } else {
          _left = size;
          _state = _State.chunk;
        }
      case _State.chunkEnd:
        if (line.isNotEmpty) {
          throw const FormatException('A chunk ran past its size.');
        }
        _state = _State.size;
      case _State.trailer when line.isEmpty:
        _state = _State.done;
      case _State.trailer:
        _header(trailers, line);
      case _:
        break;
    }
  }

  void _endHead() {
    final code = status!;
    if (code >= 100 && code < 200) {
      // "100 Continue" and the like come before the real answer.
      status = null;
      headers.clear();
      return;
    }
    _headed = true;
    final length = int.tryParse(headers['content-length'] ?? '');
    _chunked = (headers['transfer-encoding'] ?? '').toLowerCase().contains(
      'chunked',
    );
    if (_chunked) {
      _state = _State.size;
    } else if (code == 204 || code == 304 || length == 0) {
      _state = _State.done;
    } else if (length != null) {
      _left = length;
      _state = _State.fixed;
    } else {
      _state = _State.toEnd;
    }
    onHead(code, headers);
  }

  static void _header(Map<String, String> into, String line) {
    final colon = line.indexOf(':');
    if (colon <= 0) throw FormatException('Not an HTTP header: $line');
    final name = line.substring(0, colon).trim().toLowerCase();
    final value = line.substring(colon + 1).trim();
    final had = into[name];
    into[name] = had == null ? value : '$had, $value';
  }
}

enum _State { head, size, chunk, chunkEnd, trailer, fixed, toEnd, done }
