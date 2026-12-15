import 'dart:math' as math;
import 'dart:typed_data';

/// Follows a fragmented MP4 as it arrives and tells how much of the
/// recording has come so far, from each fragment's start time (its tfdt
/// box) and its track's time scale (the mdhd box in moov). An export of
/// 30 minutes that has sent the fragment starting 12 minutes in is about
/// 40% done.
///
/// Only the moov and moof boxes are read; the media data streams past
/// without being kept, so the cost is small whatever the clip's size.
/// Anything it can't follow leaves [received] where it was.
class Mp4Clock {
  /// How far into the clip the newest fragment starts; zero until the
  /// first one arrives.
  Duration get received => _received;
  Duration _received = Duration.zero;

  /// Ticks per second of each track, by track id.
  final _scales = <int, int>{};

  /// Each track's first decode time, which the clip's time counts from.
  final _first = <int, int>{};

  final _buf = BytesBuilder(copy: false);

  /// Bytes the current step needs: a box header, or all of a moov or moof.
  int _want = 8;

  /// The box whose content is being gathered, or null for a header.
  String? _body;

  /// Bytes left of a box that is not read, such as mdat.
  int _skip = 0;

  /// Set when the stream stops making sense, so the rest is ignored.
  bool _lost = false;

  /// A moov or moof larger than this is not gathered.
  static const _maxBox = 16 << 20;

  /// Reads the next piece of the file.
  void add(List<int> chunk) {
    var i = 0;
    while (!_lost) {
      if (_skip > 0) {
        final n = math.min(_skip, chunk.length - i);
        _skip -= n;
        i += n;
        if (_skip > 0) return;
      }
      final n = math.min(_want - _buf.length, chunk.length - i);
      if (n > 0) _buf.add(Uint8List.fromList(chunk.sublist(i, i + n)));
      i += n;
      if (_buf.length < _want) return;
      final bytes = _buf.takeBytes();
      final body = _body;
      if (body == null) {
        _header(bytes);
      } else {
        body == 'moov' ? _moov(bytes) : _moof(bytes);
        _body = null;
        _want = 8;
      }
    }
  }

  void _header(Uint8List b) {
    final d = ByteData.sublistView(b);
    var size = d.getUint32(0);
    var head = 8;
    if (size == 1) {
      if (b.length < 16) {
        // A 64-bit size follows; gather it too.
        _buf.add(b);
        _want = 16;
        return;
      }
      size = d.getUint64(8);
      head = 16;
    }
    // A size of 0 runs to the end of the file, so nothing follows it.
    if (size < head) {
      _lost = true;
      return;
    }
    final type = String.fromCharCodes(b, 4, 8);
    final rest = size - head;
    if ((type == 'moov' || type == 'moof') && rest <= _maxBox) {
      _body = type;
      _want = rest;
    } else {
      _skip = rest;
      _want = 8;
    }
  }

  /// The time scale of each track: trak > tkhd (track id) and
  /// trak > mdia > mdhd (ticks per second).
  void _moov(Uint8List b) {
    _children(b, (type, trak) {
      if (type != 'trak') return;
      int? id, scale;
      _children(trak, (type, box) {
        if (type == 'tkhd' && box.length >= 4) {
          // After version and flags, two times of 4 bytes (8 in version 1).
          final at = box[0] == 1 ? 20 : 12;
          if (box.length >= at + 4) id = _u32(box, at);
        } else if (type == 'mdia') {
          _children(box, (type, mdhd) {
            if (type != 'mdhd' || mdhd.isEmpty) return;
            final at = mdhd[0] == 1 ? 20 : 12;
            if (mdhd.length >= at + 4) scale = _u32(mdhd, at);
          });
        }
      });
      final i = id, s = scale;
      if (i != null && s != null && s > 0) _scales[i] = s;
    });
  }

  /// Each track fragment's start: moof > traf > tfhd (track id) and
  /// moof > traf > tfdt (decode time in the track's ticks).
  void _moof(Uint8List b) {
    _children(b, (type, traf) {
      if (type != 'traf') return;
      int? id, time;
      _children(traf, (type, box) {
        if (type == 'tfhd' && box.length >= 8) {
          id = _u32(box, 4);
        } else if (type == 'tfdt' && box.length >= 8) {
          time = box[0] == 1
              ? (box.length >= 12 ? _u64(box, 4) : null)
              : _u32(box, 4);
        }
      });
      final i = id, t = time;
      final scale = i == null ? null : _scales[i];
      if (i == null || t == null || scale == null) return;
      final first = _first.putIfAbsent(i, () => t);
      final at = Duration(
        microseconds: (t - first) * Duration.microsecondsPerSecond ~/ scale,
      );
      if (at > _received) _received = at;
    });
  }

  /// Calls [f] with the type and content of each box inside [b].
  static void _children(
    Uint8List b,
    void Function(String type, Uint8List content) f,
  ) {
    var at = 0;
    while (at + 8 <= b.length) {
      final d = ByteData.sublistView(b, at);
      var size = d.getUint32(0);
      var head = 8;
      if (size == 1) {
        if (at + 16 > b.length) return;
        size = d.getUint64(8);
        head = 16;
      } else if (size == 0) {
        size = b.length - at;
      }
      if (size < head || at + size > b.length) return;
      f(
        String.fromCharCodes(b, at + 4, at + 8),
        Uint8List.sublistView(b, at + head, at + size),
      );
      at += size;
    }
  }

  static int _u32(Uint8List b, int at) => ByteData.sublistView(b).getUint32(at);

  static int _u64(Uint8List b, int at) => ByteData.sublistView(b).getUint64(at);
}
