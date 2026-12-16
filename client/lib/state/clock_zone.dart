/// The clock recorded times are read in: the server's, from the POSIX TZ
/// rule it sends (such as "GMT0BST,M3.5.0/1,M10.5.0"), so a recording reads
/// as the site's clocks did wherever the app is; or this device's, when
/// the server doesn't say (servers up to 0.19.1).
///
/// Dart's own [DateTime] knows only UTC and this device's zone, so the
/// server's zone works with "wall" times: a UTC [DateTime] whose fields
/// are what the server's clock read.
class ClockZone {
  const ClockZone._(
    this.name,
    this.posix, [
    this._std,
    this._dst,
    this._dstStart,
    this._dstEnd,
  ]);

  /// This device's zone.
  static const local = ClockZone._('', '');

  /// The zone [posix] describes, named [name] (such as "Europe/London");
  /// null when [posix] is empty or can't be read, so the caller falls back
  /// to [local].
  static ClockZone? parse(String posix, {String name = ''}) {
    final p = _Posix(posix.trim());
    try {
      final std = p.zone();
      if (std == null) return null;
      if (p.done) return ClockZone._(name, posix, std);
      var dstName = p.name();
      if (dstName == null) return null;
      // Daylight saving is an hour ahead unless it says otherwise.
      var dstOffset = std.offset + const Duration(hours: 1);
      if (!p.done && p.peek != ',') {
        final o = p.offset();
        if (o == null) return null;
        dstOffset = o;
      }
      final dst = _Part(dstName, dstOffset);
      // No rule: the United States' since 2007, as POSIX systems assume.
      var start = const _Rule.month(3, 2, 0, Duration(hours: 2));
      var end = const _Rule.month(11, 1, 0, Duration(hours: 2));
      if (!p.done) {
        if (!p.take(',')) return null;
        final a = p.rule();
        if (a == null || !p.take(',')) return null;
        final b = p.rule();
        if (b == null || !p.done) return null;
        start = a;
        end = b;
      }
      return ClockZone._(name, posix, std, dst, start, end);
    } on FormatException {
      return null;
    }
  }

  /// The zone's own name, such as "Europe/London"; empty for [local] or
  /// when the server didn't say.
  final String name;

  /// The rule it was read from; empty for [local].
  final String posix;

  final _Part? _std, _dst;
  final _Rule? _dstStart, _dstEnd;

  /// Whether this is this device's zone.
  bool get isLocal => _std == null;

  /// How far ahead of UTC the zone's clock is at [t].
  Duration offsetAt(DateTime t) {
    if (_std == null) return t.toLocal().timeZoneOffset;
    return _part(t).offset;
  }

  /// The zone's short name at [t], such as "GMT" or "BST".
  String abbreviation(DateTime t) {
    if (isLocal) return t.toLocal().timeZoneName;
    return _part(t).name;
  }

  _Part _part(DateTime t) {
    final s = _std!, d = _dst;
    if (d == null) return s;
    final utc = t.toUtc();
    final year = utc.add(s.offset).year;
    // Each change is given in the clock time in force just before it.
    final on = _dstStart!.instant(year, s.offset);
    final off = _dstEnd!.instant(year, d.offset);
    final inDst = on.isBefore(off)
        ? !utc.isBefore(on) && utc.isBefore(off)
        // South of the equator, daylight saving runs over the new year.
        : !(!utc.isBefore(off) && utc.isBefore(on));
    return inDst ? d : s;
  }

  /// [t] as the zone's clock reads it. For [local] that is [t] in this
  /// device's time; otherwise a UTC time whose fields are the zone's.
  DateTime wall(DateTime t) {
    if (isLocal) return t.toLocal();
    final utc = t.toUtc();
    return utc.add(offsetAt(utc));
  }

  /// The moment the zone's clock reads the time given, normalised as
  /// [DateTime] does (so day 32 is the next month's first). A time the
  /// clock skips when it goes forward reads as just after the change.
  DateTime at(
    int year, [
    int month = 1,
    int day = 1,
    int hour = 0,
    int minute = 0,
    int second = 0,
    int millisecond = 0,
  ]) {
    if (isLocal) {
      return DateTime(year, month, day, hour, minute, second, millisecond);
    }
    final wall = DateTime.utc(
      year,
      month,
      day,
      hour,
      minute,
      second,
      millisecond,
    );
    var guess = wall.subtract(_std!.offset);
    for (var i = 0; i < 3; i++) {
      final next = wall.subtract(offsetAt(guess));
      if (next == guess) break;
      guess = next;
    }
    return guess;
  }

  /// Whether the zone's clock reads differently from this device's at
  /// [t], so the app should say whose time it shows.
  bool differsHere(DateTime t) =>
      !isLocal && offsetAt(t) != t.toLocal().timeZoneOffset;

  @override
  bool operator ==(Object other) =>
      other is ClockZone && other.posix == posix && other.name == name;

  @override
  int get hashCode => Object.hash(posix, name);

  @override
  String toString() => isLocal ? 'ClockZone.local' : 'ClockZone($name $posix)';
}

/// A part of the year: standard time or daylight saving.
class _Part {
  const _Part(this.name, this.offset);

  final String name;

  /// How far ahead of UTC.
  final Duration offset;
}

/// When daylight saving starts or ends: "Mm.w.d" (the [week]th [weekday]
/// of [month], 5 for the last), "Jn" (day n of 365, never 29 February) or
/// "n" (day n from 0, counting 29 February), at [time] on the clock in
/// force before the change.
class _Rule {
  const _Rule.month(this.month, this.week, this.weekday, this.time)
    : julian = -1,
      zeroBased = -1;
  const _Rule.julian(this.julian, this.time)
    : month = 0,
      week = 0,
      weekday = 0,
      zeroBased = -1;
  const _Rule.day(this.zeroBased, this.time)
    : month = 0,
      week = 0,
      weekday = 0,
      julian = -1;

  final int month, week, weekday, julian, zeroBased;
  final Duration time;

  /// The moment of the change in [year], for a clock [before] ahead of
  /// UTC until then.
  DateTime instant(int year, Duration before) {
    DateTime date;
    if (julian > 0) {
      final leap = DateTime.utc(year, 3, 0).day == 29;
      date = DateTime.utc(year, 1, julian + (leap && julian >= 60 ? 1 : 0));
    } else if (zeroBased >= 0) {
      date = DateTime.utc(year, 1, 1 + zeroBased);
    } else {
      final first = DateTime.utc(year, month, 1);
      // DateTime counts Monday as 1 and Sunday as 7; POSIX Sunday as 0.
      var day = 1 + (weekday - first.weekday % 7 + 7) % 7 + (week - 1) * 7;
      final days = DateTime.utc(year, month + 1, 0).day;
      while (day > days) {
        day -= 7;
      }
      date = DateTime.utc(year, month, day);
    }
    return date.add(time).subtract(before);
  }
}

/// Reads a POSIX TZ rule, one piece at a time.
class _Posix {
  _Posix(this.s);

  final String s;
  int i = 0;

  bool get done => i >= s.length;
  String get peek => done ? '' : s[i];

  bool take(String c) {
    if (peek != c) return false;
    i++;
    return true;
  }

  /// A name and its offset.
  _Part? zone() {
    final n = name();
    if (n == null) return null;
    final o = offset();
    if (o == null) return null;
    return _Part(n, o);
  }

  /// A name of three or more letters, or anything in <>.
  String? name() {
    if (take('<')) {
      final end = s.indexOf('>', i);
      if (end < 0) return null;
      final n = s.substring(i, end);
      i = end + 1;
      return n;
    }
    final start = i;
    while (!done && RegExp('[A-Za-z]').hasMatch(peek)) {
      i++;
    }
    return i - start >= 3 ? s.substring(start, i) : null;
  }

  /// "[+-]h[:mm[:ss]]", hours west of Greenwich: returned as how far the
  /// clock is ahead of UTC.
  Duration? offset() {
    final t = time();
    return t == null ? null : -t;
  }

  /// "[+-]h[:mm[:ss]]".
  Duration? time() {
    var sign = 1;
    if (take('-')) {
      sign = -1;
    } else {
      take('+');
    }
    final h = number();
    if (h == null) return null;
    var m = 0, sec = 0;
    if (take(':')) {
      m = number() ?? (throw const FormatException('minutes'));
      if (take(':')) {
        sec = number() ?? (throw const FormatException('seconds'));
      }
    }
    return Duration(hours: h, minutes: m, seconds: sec) * sign;
  }

  int? number() {
    final start = i;
    while (!done && '0123456789'.contains(peek)) {
      i++;
    }
    return i == start ? null : int.parse(s.substring(start, i));
  }

  _Rule? rule() {
    Duration at() {
      if (!take('/')) return const Duration(hours: 2);
      return time() ?? (throw const FormatException('time'));
    }

    if (take('M')) {
      final m = number();
      if (m == null || m < 1 || m > 12 || !take('.')) return null;
      final w = number();
      if (w == null || w < 1 || w > 5 || !take('.')) return null;
      final d = number();
      if (d == null || d > 6) return null;
      return _Rule.month(m, w, d, at());
    }
    if (take('J')) {
      final n = number();
      if (n == null || n < 1 || n > 365) return null;
      return _Rule.julian(n, at());
    }
    final n = number();
    if (n == null || n > 365) return null;
    return _Rule.day(n, at());
  }
}
