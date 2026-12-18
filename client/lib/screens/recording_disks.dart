import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText, olderServer;
import '../api/disks.dart';
import '../api/health.dart' show HealthLevel;
import '../state/board.dart';
import '../ui/confirm_identity.dart';
import '../ui/widgets.dart' show formatBytes;
import 'health.dart' show healthColor, healthIcon;
import '../ui/theme.dart';

const _months = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

/// [t] as "15 Nov", in local time.
String diskDay(DateTime t) {
  final l = t.toLocal();
  return '${l.day} ${_months[l.month - 1]}';
}

String _clock(DateTime t) {
  final l = t.toLocal();
  String two(int n) => '$n'.padLeft(2, '0');
  return '${two(l.hour)}:${two(l.minute)}';
}

/// A disk's name in quotes, as messages give it: “Disk 2”.
String quotedDisk(String label) => '“$label”';

/// [parts] joined into one line, leaving out the empty ones.
String _sentences(List<String> parts) =>
    parts.where((p) => p.isNotEmpty).join(' ');

String _cameraCount(int n) => n == 1 ? '1 camera is' : '$n cameras are';

/// What a disk that is not connected means for the cameras that would
/// record onto it, as System health says it: those no other disk can
/// take ([RecordingDisk.stopped]) are not recording, the others
/// ([RecordingDisk.away]) moved. The recordings folder in use when it is
/// no recording disk (id 0) is where every camera records. Empty when no
/// camera would record onto it.
String _camerasGone(RecordingDisk d) {
  if (d.stopped > 0) {
    return 'No other disk can take its cameras, so '
        '${_cameraCount(d.stopped)} not recording.';
  }
  if (d.away > 0) return 'Its cameras moved to other disks.';
  if (d.id == 0) return 'No camera is recording.';
  return '';
}

/// The same for a disk with an error, where cameras no other disk can
/// take may keep recording on it (one barred for write errors, or slow
/// to answer).
String _camerasNow(RecordingDisk d) {
  if (d.stopped == 0 && d.streams > 0) {
    return 'No other disk can take its cameras, so they keep recording on '
        'it.';
  }
  return _camerasGone(d);
}

/// The chip and line a disk card shows for its state (section 12.4 of
/// docs/product/recording-disks-design.md): the chip's words, how bad
/// it is, and the line under it (empty for none). [poolFull] says every
/// disk is full.
(String, HealthLevel, String) diskStateText(
  RecordingDisk d, {
  bool poolFull = false,
}) {
  switch (d.state) {
    case DiskState.noAccess:
      return ('Waiting for access', HealthLevel.warning, '');
    case DiskState.offline:
      final since = d.offlineSince ?? d.stateSince;
      return switch (d.reason) {
        DiskReason.missingMarker => (
          'Not connected',
          HealthLevel.critical,
          'The folder has lost its .amaxvms-recordings file. If the right '
              'disk is connected, choose Use this folder as it is.',
        ),
        DiskReason.wrongDisk => (
          'Different disk',
          HealthLevel.critical,
          'A different disk is connected at this folder.',
        ),
        _ => (
          'Not connected',
          HealthLevel.critical,
          _sentences([
            since == null
                ? 'Not connected.'
                : 'Not connected since ${_clock(since)}.',
            _camerasGone(d),
            'The video recorded on it plays again when it is back.',
          ]),
        ),
      };
    case DiskState.error:
      final moved = _camerasNow(d);
      String failing(String line) => _sentences([line, moved]);
      return switch (d.reason) {
        DiskReason.readOnly => (
          'Read-only',
          HealthLevel.critical,
          failing('The disk has become read-only, often after a disk error.'),
        ),
        DiskReason.ioError => (
          'Disk errors',
          HealthLevel.critical,
          failing('The disk reports read or write errors.'),
        ),
        DiskReason.notAnswering => (
          'Not answering',
          HealthLevel.critical,
          failing('The disk stopped answering.'),
        ),
        DiskReason.writeErrors => (
          'Recording failed',
          HealthLevel.warning,
          _sentences([
            d.stopped == 0 && d.streams == 0 && d.away > 0
                ? 'Recording on it kept failing, so its cameras moved to '
                      'other disks.'
                : failing('Recording on it kept failing.'),
            // Cameras kept on it record there still: the bar keeps only
            // new ones off it.
            if (d.barredUntil != null && (d.stopped > 0 || d.streams == 0))
              'It takes new recordings again at ${_clock(d.barredUntil!)}.',
          ]),
        ),
        DiskReason.link => (
          'Not usable',
          HealthLevel.critical,
          'The folder has become a link to another folder. Pick the real '
              'folder: remove this disk and add that one.',
        ),
        _ => (
          'Disk error',
          HealthLevel.critical,
          _sentences([d.detail, moved]),
        ),
      };
    case DiskState.full:
      return (
        'Full',
        HealthLevel.warning,
        poolFull
            ? 'Every disk is full: the oldest recordings on it are deleted to '
                  'make room.'
            : 'New recordings go to other disks. Its video is kept until it '
                  'passes retention.',
      );
    case DiskState.draining:
    case DiskState.ok when d.draining:
      if (d.recordingsBytes == 0) {
        return (
          'Not taking new recordings',
          HealthLevel.ok,
          'Empty. You can remove it.',
        );
      }
      final by = d.emptyBy;
      return (
        'Not taking new recordings',
        HealthLevel.ok,
        'Its video plays and is deleted as it passes retention'
            '${by == null ? '' : ': empty by about ${diskDay(by)}'}. '
            'Bookmarked video stays until the bookmark is removed.',
      );
    case DiskState.ok:
      return (d.streams > 0 ? 'Recording' : 'Ready', HealthLevel.ok, '');
    case DiskState.unknown:
      return (
        'Unknown',
        HealthLevel.warning,
        'This app doesn’t know the disk’s state. Update the app.',
      );
  }
}

/// What a refused disk change means, for people (sections 12.5 and 12.7).
/// [labels] names the listed disks by id; [path] is the folder asked for.
String diskRefusalText(
  DiskRefused e, {
  String path = '',
  Map<int, String> labels = const {},
}) {
  String disk() => quotedDisk(labels[e.diskId] ?? 'Disk ${e.diskId}');
  return switch (e.code) {
    'same_disk' =>
      'That folder shares its space with ${disk()}. Use one folder per disk.',
    'nested' =>
      'That folder is inside ${disk()}, or holds it. Pick a folder on '
          'another disk.',
    'not_empty' =>
      'The folder already holds other files. Pick an empty folder.',
    'already_added' => 'That folder is already ${disk()}.',
    'belongs_to' =>
      'That folder holds ${disk()}. Connect the right disk, or remove '
          '${disk()} first.',
    'not_connected' when e.why == 'mapped_drive' =>
      'The server can’t see drive letters mapped by a person. Give the '
          'folder’s full network path, such as \\\\nas\\video\\amaxvms.',
    'not_connected' =>
      'The server can’t see ${path.isEmpty ? 'that folder' : path}. Check '
          'that its disk is connected.',
    'bad_path' => switch (e.why) {
      'system' => 'That is a system folder. Pick a folder on another disk.',
      'mount_root' => 'Pick a folder on that disk, not the disk itself.',
      'link' => 'Pick the real folder, not a link to it.',
      'hidden' => 'Pick a folder that isn’t hidden.',
      'home' => 'That is a person’s home folder. Pick a folder in it.',
      'data_folder' => 'That is the server’s own folder. Pick another.',
      'relative' =>
        'Give the folder’s full path, such as /mnt/video2/amaxvms or '
            'E:\\Amax VMS Recordings.',
      _ => e.message,
    },
    'last_disk' =>
      'Add another disk first: no other disk can take its '
          'recordings.',
    'fixed' =>
      'The server’s -recordings setting names this folder. Take it out of '
          'the service’s settings in the Amax Server Admin Tool first.',
    _ => e.message,
  };
}

/// Server settings › Recording disks: where video is kept, each disk's
/// state, and adding, stopping, renaming and removing disks. Admins only.
class RecordingDisksTab extends StatefulWidget {
  const RecordingDisksTab({super.key, required this.source, this.board});

  final RecordingDiskSource source;

  /// Live events, so changes to the disks show; null leaves that out.
  final Board? board;

  @override
  State<RecordingDisksTab> createState() => _RecordingDisksTabState();
}

class _RecordingDisksTabState extends State<RecordingDisksTab> {
  RecordingDisks? _disks;
  String? _error;
  bool _older = false;
  bool _more = false;
  int _seen = 0;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _seen = widget.board?.storageVersion ?? 0;
    widget.board?.addListener(_onBoard);
    _load();
  }

  @override
  void didUpdateWidget(RecordingDisksTab old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board?.removeListener(_onBoard);
      widget.board?.addListener(_onBoard);
    }
  }

  @override
  void dispose() {
    widget.board?.removeListener(_onBoard);
    super.dispose();
  }

  void _onBoard() {
    final v = widget.board!.storageVersion;
    if (v == _seen) return;
    _seen = v;
    if (!_older) _load();
  }

  Future<void> _load() async {
    final run = ++_run;
    try {
      final d = await widget.source.recordingDisks();
      if (!mounted || run != _run) return;
      setState(() {
        _disks = d;
        _error = null;
      });
    } catch (e) {
      if (olderServer(e)) _known[widget.source] = false;
      if (!mounted || run != _run) return;
      setState(() {
        _older = olderServer(e);
        _error = errorText(e);
      });
    }
  }

  Map<int, String> get _labels => {
    for (final d in _disks?.disks ?? const <RecordingDisk>[]) d.id: d.label,
  };

  void _snack(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  Future<void> _add() async {
    final added = await showDialog<DiskAdded>(
      context: context,
      builder: (_) => AddDiskDialog(source: widget.source, labels: _labels),
    );
    if (added == null || !mounted) return;
    final name = quotedDisk(added.disk.label);
    _snack(switch (added.status) {
      200 => '$name is now at ${added.disk.path}.',
      202 =>
        '$name is waiting for access. It is used once the server can '
            'write to it.',
      _ => '$name added. New recordings can go there now.',
    });
    await _load();
  }

  /// Runs a change of [d] through [withIdentity], then says [done] and
  /// reads the disks again; a refusal is said in words.
  Future<void> _change(
    RecordingDisk d,
    Future<Object> Function(String password, String code) run, {
    required String done,
    String action = 'Confirm',
  }) async {
    try {
      final got = await withIdentity(context, run, action: action);
      if (got == null || !mounted) return;
      _snack(done);
    } on DiskRefused catch (e) {
      if (mounted) _snack(diskRefusalText(e, labels: _labels));
    } catch (e) {
      if (mounted) _snack(errorText(e));
    }
    await _load();
  }

  Future<void> _mode(RecordingDisk d, String mode) => _change(
    d,
    (p, c) => widget.source.updateRecordingDisk(
      d.id,
      mode: mode,
      confirmPassword: p,
      confirmCode: c,
    ),
    done: mode == 'drain'
        ? '${quotedDisk(d.label)} takes no new recordings. Its cameras move '
              'to other disks.'
        : '${quotedDisk(d.label)} takes new recordings again.',
  );

  Future<void> _rename(RecordingDisk d) async {
    final label = await showDialog<String>(
      context: context,
      builder: (_) => _RenameDialog(label: d.label),
    );
    if (label == null || label == d.label || !mounted) return;
    await _change(
      d,
      (p, c) => widget.source.updateRecordingDisk(
        d.id,
        label: label,
        confirmPassword: p,
        confirmCode: c,
      ),
      done: 'Renamed to ${quotedDisk(label)}.',
    );
  }

  Future<void> _reserve(RecordingDisk d) async {
    final got = await showDialog<(double?,)>(
      context: context,
      builder: (_) => _ReserveDialog(disk: d),
    );
    if (got == null || !mounted) return;
    final gb = got.$1;
    await _change(
      d,
      (p, c) => widget.source.updateRecordingDisk(
        d.id,
        setReserve: true,
        reserveGb: gb,
        confirmPassword: p,
        confirmCode: c,
      ),
      done: gb == null
          ? '${quotedDisk(d.label)} keeps the server’s free space.'
          : '${quotedDisk(d.label)} keeps ${_gb(gb)} free.',
      action: 'Keep this free',
    );
  }

  Future<void> _useFound(RecordingDisk d) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Use this folder as it is?'),
        content: Text(
          'Use ${d.path} as ${quotedDisk(d.label)} again? Do this only if '
          'the right disk is connected there. Recordings already in the '
          'folder will play as this server’s.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Use folder'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    await _change(
      d,
      (p, c) => widget.source.updateRecordingDisk(
        d.id,
        useFound: true,
        confirmPassword: p,
        confirmCode: c,
      ),
      done: '${quotedDisk(d.label)} uses ${d.path} again.',
      action: 'Use folder',
    );
  }

  Future<void> _remove(RecordingDisk d) async {
    final removed = await showDialog<DiskRemoved>(
      context: context,
      builder: (_) =>
          RemoveDiskDialog(source: widget.source, disk: d, labels: _labels),
    );
    if (removed == null || !mounted) return;
    _snack(
      removed.recordingsBytes > 0
          ? '${quotedDisk(removed.label)} removed. Its recordings stay in '
                '${removed.path}.'
          : '${quotedDisk(removed.label)} removed.',
    );
    await _load();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    if (_older) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text(
            'This server keeps recordings in one folder. Update the server '
            'to add disks.',
            style: muted,
          ),
        ),
      );
    }
    final disks = _disks;
    if (disks == null) {
      final error = _error;
      return Center(
        child: error == null
            ? const CircularProgressIndicator()
            : Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(error),
                  const SizedBox(height: 12),
                  OutlinedButton(
                    onPressed: _load,
                    child: const Text('Try again'),
                  ),
                ],
              ),
      );
    }
    return RefreshIndicator(
      onRefresh: _load,
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Card(
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const Text(recordingDisksHelp),
                  if (_more) ...[
                    const SizedBox(height: 8),
                    const Text(recordingDisksMore),
                  ],
                  Align(
                    alignment: Alignment.centerLeft,
                    child: TextButton(
                      onPressed: () => setState(() => _more = !_more),
                      child: Text(_more ? 'Less' : 'More'),
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 8),
          PoolCard(disks: disks),
          const SizedBox(height: 8),
          Row(
            children: [
              Expanded(
                child: Text('Disks', style: theme.textTheme.titleMedium),
              ),
              FilledButton.icon(
                onPressed: _add,
                icon: const Icon(Icons.add),
                label: const Text('Add disk'),
              ),
            ],
          ),
          const SizedBox(height: 8),
          for (final d in disks.disks)
            DiskCard(
              disk: d,
              poolFull: disks.pool.full,
              onMode: (mode) => _mode(d, mode),
              onRename: () => _rename(d),
              onReserve: () => _reserve(d),
              onRemove: () => _remove(d),
              onUseFound: () => _useFound(d),
            ),
        ],
      ),
    );
  }
}

/// The help at the top of Recording disks; "More" adds [recordingDisksMore].
const recordingDisksHelp =
    'Recordings are spread over these disks. Each camera stream records onto '
    'one disk at a time. The server picks the disk with the most room for '
    'it, and moves it when that disk fills up, stops taking recordings or '
    'drops out. Video plays, exports and shows in search the same wherever '
    'it was recorded. When every disk is full, each camera keeps the same '
    'share of its retention on every disk, so the oldest recordings go '
    'first.';

const recordingDisksMore =
    'Adding a disk here doesn’t change the disk itself. To make a disk '
    'bigger, or to join several disks into one (RAID, Storage Spaces, LVM), '
    'do it in the operating system, then keep using the same folder here. '
    '${AppBrand.name} doesn’t copy video between disks: video stays where it was '
    'recorded until its retention ends. A camera that moves to another disk '
    'loses up to one key-frame interval of video.';

String _gb(double gb) =>
    '${gb == gb.roundToDouble() ? gb.toStringAsFixed(0) : gb.toStringAsFixed(1)} GB';

/// A bar of [used] out of [total], with the free space kept ([reserve])
/// marked at its end.
class DiskBar extends StatelessWidget {
  const DiskBar({
    super.key,
    required this.total,
    required this.used,
    this.reserve = 0,
  });

  final int total, used, reserve;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final fill = total <= 0 ? 0.0 : (used / total).clamp(0.0, 1.0);
    final mark = total <= 0 || reserve <= 0
        ? null
        : ((total - reserve) / total).clamp(0.0, 1.0);
    return SizedBox(
      height: 10,
      child: LayoutBuilder(
        builder: (context, box) => Stack(
          children: [
            Positioned.fill(
              child: LinearProgressIndicator(
                value: fill,
                minHeight: 10,
                borderRadius: BorderRadius.circular(5),
              ),
            ),
            if (mark != null)
              Positioned(
                left: (box.maxWidth * mark - 1).clamp(0, box.maxWidth - 2),
                top: 0,
                bottom: 0,
                child: Container(width: 2, color: scheme.onSurface),
              ),
          ],
        ),
      ),
    );
  }
}

/// All the disks that take recordings, together (section 12.3).
class PoolCard extends StatelessWidget {
  const PoolCard({super.key, required this.disks});

  final RecordingDisks disks;

  /// The card's lines, for tests.
  static List<String> lines(RecordingPool p) {
    final n = p.taking;
    final on = n == 1 ? 'on 1 disk' : 'on $n disks';
    final out = <String>[
      '${formatBytes(p.free)} free of ${formatBytes(p.total)} $on. '
          'Recordings use ${formatBytes(p.recordingsBytes)}.',
    ];
    final days = p.daysHeld;
    if (days != null) {
      final held =
          'At the current rate ${n == 1 ? 'the disk holds' : 'the disks hold'} '
          'about ${days == 1 ? '1 day' : '$days days'}';
      out.add(
        p.retentionMet || p.retentionTargetDays <= 0
            ? '$held.'
            : '$held, so the oldest are deleted before '
                  '${p.retentionTargetDays} days.',
      );
    }
    if (p.full) {
      out.add(
        'All disks are full: the oldest recordings are deleted to make room.',
      );
    }
    if (p.notRecording > 0) {
      out.add(
        p.notRecording == 1
            ? '1 camera is not recording: no disk can take it.'
            : '${p.notRecording} cameras are not recording: no disk can take '
                  'them.',
      );
    }
    return out;
  }

  @override
  Widget build(BuildContext context) {
    final p = disks.pool;
    final theme = Theme.of(context);
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('All disks', style: theme.textTheme.titleMedium),
            const SizedBox(height: 8),
            DiskBar(total: p.total, used: p.total - p.free, reserve: p.reserve),
            const SizedBox(height: 8),
            for (final l in lines(p))
              Padding(padding: const EdgeInsets.only(top: 2), child: Text(l)),
          ],
        ),
      ),
    );
  }
}

/// One disk: its state, space and what records there, with a menu of
/// what an admin can do to it (section 12.4).
class DiskCard extends StatelessWidget {
  const DiskCard({
    super.key,
    required this.disk,
    this.poolFull = false,
    this.onMode,
    this.onRename,
    this.onReserve,
    this.onRemove,
    this.onUseFound,
  });

  final RecordingDisk disk;
  final bool poolFull;
  final ValueChanged<String>? onMode;
  final VoidCallback? onRename, onReserve, onRemove, onUseFound;

  /// The size line: "8 TB · 6.5 TB free · recordings use 1.4 TB ·
  /// 42 cameras record here · oldest video 15 Nov".
  static String sizeLine(RecordingDisk d) => [
    if (d.total != null) formatBytes(d.total!),
    if (d.free != null) '${formatBytes(d.free!)} free',
    'recordings use ${formatBytes(d.recordingsBytes)}',
    if (d.cameras > 0)
      d.cameras == 1
          ? '1 camera records here'
          : '${d.cameras} cameras record here',
    if (d.oldest != null) 'oldest video ${diskDay(d.oldest!)}',
  ].join(' · ');

  @override
  Widget build(BuildContext context) {
    final d = disk;
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final (chip, level, line) = diskStateText(d, poolFull: poolFull);
    final draining = d.draining || d.state == DiskState.draining;
    final useFound =
        d.state == DiskState.offline &&
        (d.reason == DiskReason.missingMarker ||
            d.reason == DiskReason.wrongDisk);
    return Card(
      key: ValueKey('disk ${d.id}'),
      margin: const EdgeInsets.only(bottom: 12),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 8, 8, 16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(d.label, style: theme.textTheme.titleMedium),
                ),
                _StateChip(chip, level),
                if (d.unstable) ...[
                  const SizedBox(width: 6),
                  const _StateChip('Unstable', HealthLevel.warning),
                ],
                // The recordings folder in use when it is no recording
                // disk (id 0) can't be changed here: the line below says
                // how to make it one.
                if (d.id != 0)
                  PopupMenuButton<String>(
                    tooltip: 'Disk actions',
                    onSelected: (v) => switch (v) {
                      'drain' => onMode?.call('drain'),
                      'record' => onMode?.call('record'),
                      'rename' => onRename?.call(),
                      'reserve' => onReserve?.call(),
                      'remove' => onRemove?.call(),
                      'use_found' => onUseFound?.call(),
                      _ => null,
                    },
                    itemBuilder: (_) => [
                      draining
                          ? const PopupMenuItem(
                              value: 'record',
                              child: Text('Take new recordings'),
                            )
                          : const PopupMenuItem(
                              value: 'drain',
                              child: Text('Stop new recordings'),
                            ),
                      const PopupMenuItem(
                        value: 'rename',
                        child: Text('Rename'),
                      ),
                      const PopupMenuItem(
                        value: 'reserve',
                        child: Text('Free space to keep…'),
                      ),
                      if (useFound)
                        const PopupMenuItem(
                          value: 'use_found',
                          child: Text('Use this folder as it is…'),
                        ),
                      const PopupMenuItem(
                        value: 'remove',
                        child: Text('Remove…'),
                      ),
                    ],
                  ),
              ],
            ),
            SelectableText(d.path, style: muted),
            const SizedBox(height: 8),
            if (d.total != null && d.free != null) ...[
              DiskBar(
                total: d.total!,
                used: d.total! - d.free!,
                reserve: d.reserve,
              ),
              const SizedBox(height: 8),
            ],
            Text(sizeLine(d)),
            if (line.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Text(line),
              ),
            if (d.unstable)
              const Padding(
                padding: EdgeInsets.only(top: 6),
                child: Text(
                  'It has dropped out several times in the last hour, so it '
                  'takes no new recordings until it has stayed connected for '
                  'an hour.',
                ),
              ),
            if (d.id == 0)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Text(
                  'This folder is not a recording disk yet, so it can’t be '
                  'changed here. Add it with Add disk to make it one.',
                  style: muted,
                ),
              ),
            if (d.retired)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Text(
                  'The server recorded here before its recordings folder '
                  'changed. Choose Take new recordings to use it again, or '
                  'remove it.',
                  style: muted,
                ),
              ),
            if (d.state == DiskState.noAccess && d.grant != null)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: GrantView(grant: d.grant!),
              ),
          ],
        ),
      ),
    );
  }
}

class _StateChip extends StatelessWidget {
  const _StateChip(this.text, this.level);

  final String text;
  final HealthLevel level;

  @override
  Widget build(BuildContext context) {
    final colour = healthColor(context, level);
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
      decoration: BoxDecoration(
        border: Border.all(color: colour),
        borderRadius: BorderRadius.circular(12),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(healthIcon(level), size: 14, color: colour),
          const SizedBox(width: 4),
          Text(text, style: Theme.of(context).textTheme.labelMedium),
        ],
      ),
    );
  }
}

/// What to do so the server can write to a disk's folder (section 12.6).
class GrantView extends StatelessWidget {
  const GrantView({super.key, required this.grant});

  final DiskGrant grant;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final g = grant;
    final lead = switch (g.kind) {
      'command' =>
        'The server can’t write to this folder yet. On the server, run this '
            'as an administrator:',
      _ => g.text,
    };
    final tail = switch (g.kind) {
      'command' =>
        'Or open the Amax Server Admin Tool and choose Give access. The disk '
            'is used by itself within a minute.',
      'mount' =>
        'Then remount the disk. The disk is used by itself within a '
            'minute.',
      _ => '',
    };
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Give the server access', style: theme.textTheme.titleSmall),
        const SizedBox(height: 4),
        Text(lead),
        if (g.command.isNotEmpty) ...[
          const SizedBox(height: 8),
          Row(
            children: [
              Expanded(
                child: Container(
                  padding: const EdgeInsets.all(8),
                  color: theme.colorScheme.surfaceContainerHighest,
                  child: SelectableText(
                    g.command,
                    style: const TextStyle(fontFamily: 'monospace'),
                  ),
                ),
              ),
              IconButton(
                tooltip: 'Copy',
                icon: const Icon(Icons.copy),
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: g.command));
                  ScaffoldMessenger.maybeOf(context)
                      ?.showSnackBar(const SnackBar(content: Text('Copied.')));
                },
              ),
            ],
          ),
        ],
        if (tail.isNotEmpty) ...[const SizedBox(height: 8), Text(tail)],
      ],
    );
  }
}

/// The warning under a volume that may not be there when the server
/// starts (section 12.5); empty for none.
String mountWarningText(String warning) => switch (warning) {
  'desktop' =>
    'This disk is mounted only while someone is signed in to the desktop. '
        'After a restart its cameras record on other disks until someone '
        'signs in. Add it to /etc/fstab with the nofail option so it mounts '
        'at start-up.',
  'macos_login' =>
    'macOS mounts external disks only after someone signs in. To mount them '
        'at start-up, run this once in Terminal:',
  'network' =>
    'This is a network folder. If the network or the storage stops, its '
        'cameras move to other disks. The README lists mount settings that '
        'let the server notice quickly.',
  _ => '',
};

/// The command [mountWarningText] gives for `macos_login`.
const macosAutomount =
    'sudo defaults write /Library/Preferences/SystemConfiguration/autodiskmount '
    'AutomountDisksWithoutUserLogin -bool true';

/// Add a recording disk: pick one of the server's disks or type a folder
/// (section 12.5). Pops with what was added.
class AddDiskDialog extends StatefulWidget {
  const AddDiskDialog({
    super.key,
    required this.source,
    this.labels = const {},
  });

  final RecordingDiskSource source;

  /// The listed disks' labels by id, for refusals that name one.
  final Map<int, String> labels;

  @override
  State<AddDiskDialog> createState() => _AddDiskDialogState();
}

class _AddDiskDialogState extends State<AddDiskDialog> {
  List<DiskVolume>? _volumes;
  String? _loadError;

  /// The volume picked, by index; -1 for another folder.
  int _picked = -1;
  final _folder = TextEditingController();
  final _other = TextEditingController();
  bool _busy = false;
  String? _error;

  /// Saved but waiting for access: what to do.
  DiskAdded? _waiting;

  /// The password and code last given, kept only while the dialog is open.
  (String, String) _given = ('', '');

  @override
  void initState() {
    super.initState();
    _loadVolumes();
  }

  @override
  void dispose() {
    _folder.dispose();
    _other.dispose();
    super.dispose();
  }

  Future<void> _loadVolumes() async {
    try {
      final v = await widget.source.recordingDiskVolumes();
      if (!mounted) return;
      setState(() {
        _volumes = v;
        final i = v.indexWhere((x) => x.diskId == 0 && !x.volume.system);
        if (i >= 0) _pick(i, v);
      });
    } catch (e) {
      if (mounted) setState(() => _loadError = errorText(e));
    }
  }

  void _pick(int i, [List<DiskVolume>? vols]) {
    _picked = i;
    final v = (vols ?? _volumes)![i].volume;
    _folder.text = v.folder;
  }

  String get _path => (_picked < 0 ? _other.text : _folder.text).trim();

  Future<void> _submit({bool adopt = false}) async {
    final path = _path;
    if (path.isEmpty) {
      setState(() => _error = 'Give the folder for the recordings.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final added = await withIdentity(context, (p, c) {
        // "Add anyway" sends again what was just given, rather than
        // asking for it twice.
        if (adopt && p.isEmpty) (p, c) = _given;
        _given = (p, c);
        return widget.source.addRecordingDisk(
          path,
          adopt: adopt,
          confirmPassword: p,
          confirmCode: c,
        );
      }, action: 'Add disk');
      if (!mounted) return;
      if (added == null) {
        setState(() => _busy = false);
        return;
      }
      if (added.status == 202 && added.disk.grant != null) {
        setState(() {
          _busy = false;
          _waiting = added;
        });
        return;
      }
      Navigator.pop(context, added);
    } on DiskRefused catch (e) {
      if (!mounted) return;
      setState(() => _busy = false);
      if (e.code == 'foreign' && !adopt) {
        final ok = await showDialog<bool>(
          context: context,
          builder: (context) => AlertDialog(
            title: const Text('Recordings from another server'),
            content: const Text(
              'This folder holds recordings from another ${AppBrand.name} server. '
              'Add it only if they are this server’s, for example after '
              'reinstalling it: its cameras’ video will play as this '
              'server’s cameras with the same numbers.',
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(context, false),
                child: const Text('Cancel'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(context, true),
                child: const Text('Add anyway'),
              ),
            ],
          ),
        );
        if (ok == true && mounted) await _submit(adopt: true);
        return;
      }
      setState(
        () => _error = diskRefusalText(e, path: path, labels: widget.labels),
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = errorText(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final waiting = _waiting;
    if (waiting != null) {
      return AlertDialog(
        title: Text('${quotedDisk(waiting.disk.label)} is saved'),
        content: SingleChildScrollView(
          child: GrantView(grant: waiting.disk.grant!),
        ),
        actions: [
          FilledButton(
            onPressed: () => Navigator.pop(context, waiting),
            child: const Text('Done'),
          ),
        ],
      );
    }
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final vols = _volumes;
    final warning = vols != null && _picked >= 0
        ? vols[_picked].mountWarning
        : '';
    return AlertDialog(
      title: const Text('Add a recording disk'),
      content: SizedBox(
        width: 520,
        child: SingleChildScrollView(
          child: RadioGroup<int>(
            groupValue: _picked,
            onChanged: (v) {
              if (_busy || v == null) return;
              setState(() {
                if (v >= 0) {
                  _pick(v);
                } else {
                  _picked = -1;
                }
              });
            },
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                const Text(
                  'Pick a disk on the server. Recordings go in a folder of '
                  'their own on it.',
                ),
                const SizedBox(height: 8),
                if (vols == null && _loadError == null)
                  const LinearProgressIndicator(),
                if (_loadError != null) Text(_loadError!, style: muted),
                if (vols != null)
                  for (final (i, v) in vols.indexed) _volumeTile(i, v, muted),
                RadioListTile<int>(
                  value: -1,
                  enabled: !_busy,
                  title: const Text('Another folder'),
                  subtitle: _picked == -1
                      ? TextField(
                          controller: _other,
                          enabled: !_busy,
                          decoration: const InputDecoration(
                            hintText:
                                'E:\\Amax VMS Recordings, /mnt/video2/amaxvms '
                                'or \\\\nas\\video\\amaxvms',
                          ),
                        )
                      : null,
                ),
                if (warning.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  Text(mountWarningText(warning)),
                  if (warning == 'macos_login')
                    Row(
                      children: [
                        const Expanded(
                          child: SelectableText(
                            macosAutomount,
                            style: TextStyle(fontFamily: 'monospace'),
                          ),
                        ),
                        IconButton(
                          tooltip: 'Copy',
                          icon: const Icon(Icons.copy),
                          onPressed: () => Clipboard.setData(
                            const ClipboardData(text: macosAutomount),
                          ),
                        ),
                      ],
                    ),
                ],
                const SizedBox(height: 8),
                Text(
                  'Use an empty folder on a disk that stays connected. For a '
                  'network folder give its full network path: the server '
                  'can’t see drive letters mapped by a person.',
                  style: muted,
                ),
                if (_busy) ...[
                  const SizedBox(height: 12),
                  const Row(
                    children: [
                      SizedBox.square(
                        dimension: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      ),
                      SizedBox(width: 8),
                      Text('Checking the disk…'),
                    ],
                  ),
                ],
                if (_error != null) ...[
                  const SizedBox(height: 12),
                  Text(
                    _error!,
                    style: TextStyle(color: theme.colorScheme.error),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _busy ? null : _submit,
          child: const Text('Add disk'),
        ),
      ],
    );
  }

  Widget _volumeTile(int i, DiskVolume v, TextStyle? muted) {
    final vol = v.volume;
    final name = vol.label.isEmpty ? vol.path : vol.label;
    final inUse = v.diskId != 0;
    final label = widget.labels[v.diskId] ?? 'Disk ${v.diskId}';
    return RadioListTile<int>(
      value: i,
      enabled: !_busy && !inUse,
      title: Text(
        '$name — ${formatBytes(vol.free)} free of ${formatBytes(vol.total)}',
      ),
      subtitle: inUse
          ? Text('In use as $label')
          : Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (vol.system)
                  Text(
                    'The system disk: use it only if there is no other.',
                    style: muted,
                  ),
                if (_picked == i)
                  TextField(
                    controller: _folder,
                    enabled: !_busy,
                    decoration: const InputDecoration(
                      labelText: 'Recordings go in',
                    ),
                  ),
              ],
            ),
    );
  }
}

/// Remove a disk from the list; its files stay (section 12.7). Pops with
/// what was left in its folder.
class RemoveDiskDialog extends StatefulWidget {
  const RemoveDiskDialog({
    super.key,
    required this.source,
    required this.disk,
    this.labels = const {},
  });

  final RecordingDiskSource source;
  final RecordingDisk disk;
  final Map<int, String> labels;

  /// What the dialog says about [d], with [bookmarks] and [incidents]
  /// that have video on it.
  static String text(RecordingDisk d, {int bookmarks = 0, int incidents = 0}) {
    if (d.recordingsBytes <= 0) {
      // The last count may be up to 5 minutes old, or the disk may not be
      // counted yet: the server counts it again, and asks for the
      // password if it finds recordings.
      const counted =
          'It held no recordings when last counted. The server counts it '
          'again before it is removed.';
      if (d.streams <= 0) return counted;
      return '$counted The cameras recording on it move to another disk '
          'first. If no other disk can take them, it is not removed.';
    }
    final from = d.oldest, to = d.newest;
    String range = '';
    if (from != null && to != null) {
      final a = from.toLocal(), b = to.toLocal();
      range = a.year == b.year && a.month == b.month && a.day == b.day
          ? ', from ${diskDay(from)},'
          : ', from ${diskDay(from)} to ${diskDay(to)},';
    }
    String count(int n, String one, String many) =>
        n == 1 ? '1 $one' : '$n $many';
    final held = [
      if (bookmarks > 0) count(bookmarks, 'bookmark', 'bookmarks'),
      if (incidents > 0) count(incidents, 'incident', 'incidents'),
    ];
    final marks = held.isEmpty
        ? ''
        : ' ${held.join(' and ')} ${bookmarks + incidents == 1 ? 'has' : 'have'} '
              'video on it.';
    return 'Its ${formatBytes(d.recordingsBytes)} of recordings$range will no '
        'longer play, and the server won’t delete them: they stay in '
        '${d.path} until you delete them yourself.$marks To keep the video, '
        'choose Stop new recordings instead, and remove the disk once it is '
        'empty. You can add the folder again later to play its video.';
  }

  @override
  State<RemoveDiskDialog> createState() => _RemoveDiskDialogState();
}

class _RemoveDiskDialogState extends State<RemoveDiskDialog> {
  RecordingDiskDetail? _detail;
  bool _busy = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    if (widget.disk.recordingsBytes > 0) _loadDetail();
  }

  Future<void> _loadDetail() async {
    try {
      final d = await widget.source.recordingDisk(widget.disk.id);
      if (mounted) setState(() => _detail = d);
    } catch (_) {
      // The text then leaves the bookmarks out.
    }
  }

  Future<void> _remove() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final gone = await withIdentity(
        context,
        (p, c) => widget.source.removeRecordingDisk(
          widget.disk.id,
          confirmPassword: p,
          confirmCode: c,
        ),
        action: 'Remove disk',
      );
      if (!mounted) return;
      if (gone == null) {
        setState(() => _busy = false);
        return;
      }
      Navigator.pop(context, gone);
    } on DiskRefused catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = diskRefusalText(e, labels: widget.labels);
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = errorText(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final d = widget.disk;
    final detail = _detail;
    final theme = Theme.of(context);
    return AlertDialog(
      title: Text('Remove ${quotedDisk(d.label)}?'),
      content: SizedBox(
        width: 480,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              RemoveDiskDialog.text(
                d,
                bookmarks: detail?.bookmarks.length ?? 0,
                incidents: detail?.incidents.length ?? 0,
              ),
            ),
            if (_error != null) ...[
              const SizedBox(height: 12),
              Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          style: FilledButton.styleFrom(
            backgroundColor: theme.colorScheme.error,
            foregroundColor: theme.colorScheme.onError,
          ),
          onPressed: _busy ? null : _remove,
          child: const Text('Remove disk'),
        ),
      ],
    );
  }
}

class _RenameDialog extends StatefulWidget {
  const _RenameDialog({required this.label});

  final String label;

  @override
  State<_RenameDialog> createState() => _RenameDialogState();
}

class _RenameDialogState extends State<_RenameDialog> {
  late final _name = TextEditingController(text: widget.label);

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  void _save() {
    final n = _name.text.trim();
    if (n.isNotEmpty) Navigator.pop(context, n);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Rename disk'),
    content: TextField(
      controller: _name,
      autofocus: true,
      maxLength: 64,
      decoration: const InputDecoration(labelText: 'Name'),
      onSubmitted: (_) => _save(),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _save, child: const Text('Rename')),
    ],
  );
}

/// The free space to keep on a disk, in GB; pops with `(null,)` for the
/// server's own.
class _ReserveDialog extends StatefulWidget {
  const _ReserveDialog({required this.disk});

  final RecordingDisk disk;

  @override
  State<_ReserveDialog> createState() => _ReserveDialogState();
}

class _ReserveDialogState extends State<_ReserveDialog> {
  late final _gb = TextEditingController(
    text: _gbText(widget.disk.reserve / (1 << 30)),
  );
  String? _error;

  static String _gbText(double gb) =>
      gb == gb.roundToDouble() ? gb.toStringAsFixed(0) : gb.toStringAsFixed(1);

  @override
  void dispose() {
    _gb.dispose();
    super.dispose();
  }

  double? get _value => double.tryParse(_gb.text.trim().replaceAll(',', '.'));

  bool get _rises {
    final v = _value;
    return v != null && v * (1 << 30) > widget.disk.reserve + 1;
  }

  void _save() {
    final v = _value;
    if (v == null || v < 0 || v.isNaN || v.isInfinite) {
      setState(() => _error = 'Give a size in GB, 0 or more.');
      return;
    }
    Navigator.pop(context, (v,));
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Free space to keep'),
    content: SizedBox(
      width: 420,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          TextField(
            controller: _gb,
            autofocus: true,
            keyboardType: const TextInputType.numberWithOptions(decimal: true),
            decoration: InputDecoration(
              labelText: 'Free space to keep',
              suffixText: 'GB',
              errorText: _error,
            ),
            onChanged: (_) => setState(() => _error = null),
            onSubmitted: (_) => _save(),
          ),
          const SizedBox(height: 8),
          const Text(
            'When a disk has less than this free, new recordings go to '
            'another disk, or, when every disk is full, the oldest '
            'recordings are deleted. Default: 5% of the disk, between 1 and '
            '50 GB.',
          ),
          if (_rises) ...[
            const SizedBox(height: 8),
            const Text('Keeping more free space deletes recordings now.'),
          ],
        ],
      ),
    ),
    actions: [
      if (widget.disk.reserveSet)
        TextButton(
          onPressed: () => Navigator.pop(context, (null,)),
          child: const Text('Use the default'),
        ),
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _save, child: const Text('Save')),
    ],
  );
}

/// The System tab's lines about the disks: one per disk that is not
/// working ("“Disk 2” is not connected"), for [disks].
List<String> diskProblemLines(List<RecordingDisk> disks) => [
  for (final d in disks)
    if (d.state != DiskState.ok && d.state != DiskState.draining)
      '${quotedDisk(d.label)} ${switch (d.state) {
        DiskState.offline when d.reason == DiskReason.wrongDisk => 'has a different disk connected',
        DiskState.offline => 'is not connected',
        DiskState.full => 'is full',
        DiskState.noAccess => 'is waiting for access',
        DiskState.error => 'has a problem: ${diskStateText(d).$1.toLowerCase()}',
        _ => 'needs attention',
      }}.',
];

/// What each server said about its recording disks: true when it has
/// them, false when it is older and has none (it answered 404); missing
/// until it was asked.
final _known = Expando<bool>('recording disks');

/// Whether [source] has recording disks: null until it is known.
bool? recordingDisksKnown(RecordingDiskSource source) => _known[source];

/// Asks [source] once whether it has recording disks, then builds with
/// [builder] again when that changes what shows: Server settings leaves
/// out Recording disks for a server older than 0.22. [source] that is no
/// [RecordingDiskSource] is never asked.
class RecordingDisksProbe extends StatefulWidget {
  const RecordingDisksProbe({
    super.key,
    required this.source,
    required this.builder,
  });

  final Object source;
  final WidgetBuilder builder;

  @override
  State<RecordingDisksProbe> createState() => _RecordingDisksProbeState();
}

class _RecordingDisksProbeState extends State<RecordingDisksProbe> {
  @override
  void initState() {
    super.initState();
    _ask();
  }

  Future<void> _ask() async {
    final s = widget.source;
    if (s is! RecordingDiskSource || _known[s] != null) return;
    try {
      await s.recordingDisks();
      _known[s] = true;
    } catch (e) {
      if (!olderServer(e)) return; // asked again next time
      _known[s] = false;
      if (mounted) setState(() {});
    }
  }

  @override
  Widget build(BuildContext context) => widget.builder(context);
}
