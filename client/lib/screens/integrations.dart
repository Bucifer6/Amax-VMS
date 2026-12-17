import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/poll.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart'
    show
        formatAgo,
        parseSilentMinutes,
        silentMinutesField,
        silentMinutesProblem;

String _message(Object e) => errorText(e);

void _snack(BuildContext context, String text) =>
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

const integrationTypes = {
  'serial': (
    'Fire or intruder panel',
    'Reads the panel\'s printer port through an IP serial converter',
    Icons.local_fire_department,
  ),
  'mqtt': (
    'MQTT',
    'Building management, IoT sensors and home automation',
    Icons.hub_outlined,
  ),
  'http': (
    'HTTP',
    'Any system that can call a web address sends points to the server',
    Icons.http,
  ),
};

/// Links to panels and other systems, and the points they report.
class IntegrationsTab extends StatefulWidget {
  const IntegrationsTab({
    super.key,
    required this.source,
    this.cameras = const [],
    this.refreshEvery = const Duration(seconds: 5),
  });

  final AdminSource source;
  final List<Camera> cameras;

  /// How often status and points reload while the tab is open.
  final Duration refreshEvery;

  @override
  State<IntegrationsTab> createState() => _IntegrationsTabState();
}

class _IntegrationsTabState extends State<IntegrationsTab> {
  List<Integration>? _list;
  List<Point> _points = const [];
  String? _error;

  /// Reloads while the tab can be seen: not while Server settings is
  /// hidden behind another page or the app is in the background.
  late final PollWhileSeen _poll;

  @override
  void initState() {
    super.initState();
    _load();
    _poll = PollWhileSeen(widget.refreshEvery, _load);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _poll.onScreen(TickerMode.valuesOf(context).enabled);
  }

  @override
  void dispose() {
    _poll.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final r = await Future.wait([
        widget.source.integrations(),
        widget.source.points(),
      ]);
      if (!mounted) return;
      setState(() {
        _list = r[0] as List<Integration>;
        _points = r[1] as List<Point>;
        _error = null;
      });
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  Future<void> _edit([Integration? current]) async {
    final saved = await showDialog<Integration>(
      context: context,
      builder: (_) =>
          IntegrationDialog(source: widget.source, current: current),
    );
    if (saved == null || !mounted) return;
    if (saved.token.isNotEmpty) await _showToken(saved);
    await _load();
  }

  Future<void> _showToken(Integration i) => showDialog<void>(
    context: context,
    builder: (context) => AlertDialog(
      title: const Text('Integration token'),
      content: SizedBox(
        width: 480,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text(
              'Copy it now: it is shown only once. The other system sends '
              'POST /api/v1/points/events with "Authorization: Bearer '
              '<token>" and a body like {"point": "smoke-1", "state": '
              '"active", "text": "Kitchen"}, or {"reset": true}.',
            ),
            const SizedBox(height: 12),
            SelectableText(i.token),
          ],
        ),
      ),
      actions: [
        TextButton.icon(
          onPressed: () {
            Clipboard.setData(ClipboardData(text: i.token));
            _snack(context, 'Token copied');
          },
          icon: const Icon(Icons.copy),
          label: const Text('Copy token'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Done'),
        ),
      ],
    ),
  );

  Future<void> _delete(Integration i) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${i.name}?'),
        content: const Text(
          'Its points go too, and maps lose their links to them.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep it'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    try {
      await widget.source.deleteIntegration(i.id);
      await _load();
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  Future<void> _newToken(Integration i) async {
    try {
      final t = await widget.source.newIntegrationToken(i.id);
      if (mounted) await _showToken(t);
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  Future<void> _editPoint(Point p) async {
    final saved = await showDialog<Point>(
      context: context,
      builder: (_) =>
          PointDialog(source: widget.source, point: p, cameras: widget.cameras),
    );
    if (saved != null) await _load();
  }

  void _showLines(Integration i) => showDialog<void>(
    context: context,
    builder: (context) => AlertDialog(
      title: Text('What ${i.name} sent'),
      content: SizedBox(
        width: 560,
        child: i.lines.isEmpty
            ? const Text('Nothing yet. Lines appear as the panel prints them.')
            : SelectableText(
                i.lines.join('\n'),
                style: const TextStyle(fontFamily: 'monospace'),
              ),
      ),
      actions: [
        FilledButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    ),
  );

  String _status(Integration i) {
    if (!i.enabled) return 'Off';
    final last = i.lastMessageAt;
    final heard = last == null
        ? null
        : 'last message ${formatAgo(last, DateTime.now())}';
    if (i.type == 'http') return heard ?? 'Waiting for systems to send points';
    final also = heard == null ? '' : ' · $heard';
    if (i.connected == true) return 'Connected to ${i.address}$also';
    return i.error.isEmpty
        ? 'Connecting to ${i.address}$also'
        : 'Not connected: ${i.error}$also';
  }

  @override
  Widget build(BuildContext context) {
    final list = _list;
    if (list == null) {
      return Center(
        child: _error == null
            ? const CircularProgressIndicator()
            : Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text('Could not load integrations: $_error'),
                  const SizedBox(height: 12),
                  OutlinedButton(
                    onPressed: _load,
                    child: const Text('Try again'),
                  ),
                ],
              ),
      );
    }
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return LayoutBuilder(
      builder: (context, box) => ListView(
        padding: EdgeInsets.symmetric(
          horizontal: box.maxWidth > 932 ? (box.maxWidth - 900) / 2 : 16,
          vertical: 16,
        ),
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  'Panels and other systems report points: detectors, zones '
                  'and inputs. Active points raise alarms on their cameras '
                  'and light up on maps.',
                  style: muted,
                ),
              ),
              const SizedBox(width: 16),
              FilledButton.icon(
                onPressed: () => _edit(),
                icon: const Icon(Icons.add),
                label: const Text('Add integration'),
              ),
            ],
          ),
          const SizedBox(height: 16),
          if (list.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 32),
              child: Text(
                'No integrations yet.',
                textAlign: TextAlign.center,
                style: muted,
              ),
            ),
          for (final i in list)
            Card(
              margin: const EdgeInsets.only(bottom: 12),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    ListTile(
                      leading: Icon(integrationTypes[i.type]?.$3),
                      title: Text(i.name),
                      subtitle: Text(
                        '${integrationTypes[i.type]?.$1 ?? i.type} · '
                        '${_status(i)}',
                      ),
                      trailing: PopupMenuButton<String>(
                        tooltip: 'Change ${i.name}',
                        onSelected: (v) => switch (v) {
                          'edit' => _edit(i),
                          'lines' => _showLines(i),
                          'token' => _newToken(i),
                          _ => _delete(i),
                        },
                        itemBuilder: (_) => [
                          const PopupMenuItem(
                            value: 'edit',
                            child: Text('Edit'),
                          ),
                          if (i.type == 'serial')
                            const PopupMenuItem(
                              value: 'lines',
                              child: Text('Show what the panel sent'),
                            ),
                          if (i.type == 'http')
                            const PopupMenuItem(
                              value: 'token',
                              child: Text('Make a new token'),
                            ),
                          const PopupMenuItem(
                            value: 'delete',
                            child: Text('Remove'),
                          ),
                        ],
                      ),
                    ),
                    for (final p in _points.where(
                      (p) => p.integrationId == i.id,
                    ))
                      ListTile(
                        dense: true,
                        contentPadding: const EdgeInsets.only(
                          left: 72,
                          right: 16,
                        ),
                        leading: Icon(
                          pointKinds[p.kind]?.$2 ?? Icons.sensors,
                          color: p.active
                              ? colors.alarm
                              : p.fault
                              ? faultColor(context)
                              : null,
                        ),
                        title: Text(
                          p.name == p.key ? p.name : '${p.name} (${p.key})',
                        ),
                        subtitle: Text(
                          [
                            switch (p.state) {
                              'active' => 'Active',
                              'fault' => 'Fault',
                              _ => 'Normal',
                            },
                            if (p.text.isNotEmpty) p.text,
                            p.cameras.isEmpty
                                ? 'no camera'
                                : '${p.cameras.length} '
                                      '${p.cameras.length == 1 ? 'camera' : 'cameras'}',
                          ].join(' · '),
                        ),
                        onTap: () => _editPoint(p),
                        trailing: const Icon(Icons.chevron_right),
                      ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// Adds or changes an integration.
class IntegrationDialog extends StatefulWidget {
  const IntegrationDialog({super.key, required this.source, this.current});

  final AdminSource source;
  final Integration? current;

  @override
  State<IntegrationDialog> createState() => _IntegrationDialogState();
}

class _PatternRow {
  _PatternRow(LinePattern p)
    : match = TextEditingController(text: p.match),
      action = p.action,
      kind = p.kind;

  final TextEditingController match;
  String action;
  String kind;

  LinePattern get value =>
      LinePattern(match: match.text, action: action, kind: kind);
}

class _IntegrationDialogState extends State<IntegrationDialog> {
  late String _type = widget.current?.type ?? 'serial';
  late final _name = TextEditingController(text: widget.current?.name ?? '');
  late final _address = TextEditingController(
    text: widget.current?.address ?? '',
  );
  late final _username = TextEditingController(
    text: widget.current?.username ?? '',
  );
  final _password = TextEditingController();
  final _passwordFocus = FocusNode();
  bool _passwordMissing = false;
  late final _topics = TextEditingController(
    text: widget.current?.topics.join('\n') ?? '',
  );
  late final _publish = TextEditingController(
    text: widget.current?.publish ?? '',
  );
  final _testLine = TextEditingController();
  late final _silent = TextEditingController(
    text: (widget.current?.silentMinutes ?? 0) > 0
        ? '${widget.current!.silentMinutes}'
        : '',
  );
  late bool _enabled = widget.current?.enabled ?? true;
  late bool _tls = widget.current?.tls ?? false;
  late String _kind = widget.current?.kind ?? 'fire';
  late final List<_PatternRow> _patterns = [
    for (final p in widget.current?.patterns ?? const <LinePattern>[])
      _PatternRow(p),
  ];
  String? _error, _testResult;
  bool _saving = false;

  bool get _isNew => widget.current == null;

  @override
  void initState() {
    super.initState();
    if (_isNew) _loadPreset();
  }

  @override
  void dispose() {
    for (final c in [
      _name,
      _address,
      _username,
      _password,
      _topics,
      _publish,
      _testLine,
      _silent,
    ]) {
      c.dispose();
    }
    for (final p in _patterns) {
      p.match.dispose();
    }
    _passwordFocus.dispose();
    super.dispose();
  }

  /// Why the broker's saved password is needed again, or null: servers
  /// after 0.19.0 send it only to the broker it was typed for, and only
  /// with TLS if it was typed with TLS.
  String? get _passwordAgain {
    final c = widget.current;
    if (c == null ||
        _type != 'mqtt' ||
        !c.passwordSet ||
        // No user name clears the password.
        _username.text.trim().isEmpty) {
      return null;
    }
    if (endpointKey(_address.text) != endpointKey(c.address)) {
      return 'The broker has changed, so enter its password again.';
    }
    if (c.tls && !_tls) return 'TLS is off now, so enter the password again.';
    return null;
  }

  Future<void> _loadPreset() async {
    try {
      final preset = await widget.source.firePanelPatterns();
      if (!mounted) return;
      setState(() {
        for (final p in _patterns) {
          p.match.dispose();
        }
        _patterns
          ..clear()
          ..addAll(preset.map(_PatternRow.new));
      });
    } catch (_) {
      // Patterns can still be typed.
    }
  }

  Future<void> _test() async {
    try {
      final r = await widget.source.testLine(
        [for (final p in _patterns) p.value],
        _kind,
        _testLine.text,
      );
      if (mounted) {
        setState(() {
          _testResult = r == null
              ? 'No pattern matches this line'
              : 'Gives: $r';
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  /// The minutes typed for [Integration.silentMinutes]: empty is 0, for
  /// no check; null when out of range.
  int? get _silentMinutes => parseSilentMinutes(_silent.text);

  Future<void> _save() async {
    final silent = _silentMinutes;
    if (silent == null) {
      setState(() => _error = silentMinutesProblem);
      return;
    }
    if (_passwordAgain != null && _password.text.isEmpty) {
      setState(() => _passwordMissing = true);
      _passwordFocus.requestFocus();
      return;
    }
    setState(() {
      _saving = true;
      _error = null;
    });
    final c = widget.current;
    final i = Integration(
      id: c?.id ?? 0,
      type: _type,
      name: _name.text.trim(),
      enabled: _enabled,
      address: _address.text.trim(),
      tls: _tls,
      username: _username.text.trim(),
      topics: [
        for (final t in _topics.text.split(RegExp(r'[\n,]')))
          if (t.trim().isNotEmpty) t.trim(),
      ],
      publish: _publish.text.trim(),
      patterns: _type == 'serial' ? [for (final p in _patterns) p.value] : [],
      kind: _kind,
      silentMinutes: silent,
    );
    try {
      final saved = await widget.source.saveIntegration(
        i,
        password: _password.text,
        clearPassword: _username.text.trim().isEmpty,
      );
      if (mounted) Navigator.pop(context, saved);
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = _message(e);
        });
      }
    }
  }

  /// How often it must send something before System health calls it
  /// silent: for panels that print a regular test, and brokers that
  /// should never go quiet.
  Widget _silentField() => silentMinutesField(
    key: const ValueKey('silent minutes'),
    controller: _silent,
    onChanged: () => setState(() {}),
  );

  Widget _kindField(String label) => DropdownButtonFormField<String>(
    initialValue: pointKinds.containsKey(_kind) ? _kind : 'other',
    decoration: InputDecoration(labelText: label),
    items: [
      for (final e in pointKinds.entries)
        DropdownMenuItem(value: e.key, child: Text(e.value.$1)),
    ],
    onChanged: (v) => setState(() => _kind = v ?? 'other'),
  );

  List<Widget> _serialFields(ThemeData theme) => [
    TextField(
      controller: _address,
      decoration: const InputDecoration(
        labelText: 'Serial converter address',
        hintText: '192.168.1.50:4001',
        helperText:
            'The converter\'s IP and TCP port, set to TCP server mode at '
            'the panel\'s baud rate',
      ),
    ),
    const SizedBox(height: 12),
    _kindField('New points are'),
    const SizedBox(height: 16),
    Row(
      children: [
        Expanded(
          child: Text('Line patterns', style: theme.textTheme.titleSmall),
        ),
        TextButton(
          onPressed: _loadPreset,
          child: const Text('Use fire panel patterns'),
        ),
      ],
    ),
    Text(
      'Tried in order; the first that matches a line wins. Name the device '
      'with groups (?P<loop>…)(?P<device>…), (?P<zone>…) or (?P<point>…).',
      style: theme.textTheme.bodySmall,
    ),
    const SizedBox(height: 8),
    for (final (n, p) in _patterns.indexed)
      Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: TextField(
                controller: p.match,
                style: AmaxType.code,
                decoration: InputDecoration(labelText: 'Pattern ${n + 1}'),
              ),
            ),
            const SizedBox(width: 8),
            SizedBox(
              width: 160,
              child: DropdownButtonFormField<String>(
                isExpanded: true,
                initialValue: p.action,
                decoration: const InputDecoration(labelText: 'Makes it'),
                items: const [
                  DropdownMenuItem(value: 'active', child: Text('Active')),
                  DropdownMenuItem(value: 'normal', child: Text('Normal')),
                  DropdownMenuItem(value: 'fault', child: Text('Fault')),
                  DropdownMenuItem(value: 'reset', child: Text('Reset all')),
                ],
                onChanged: (v) => setState(() => p.action = v ?? 'active'),
              ),
            ),
            IconButton(
              tooltip: 'Remove pattern ${n + 1}',
              onPressed: () => setState(() {
                _patterns.removeAt(n).match.dispose();
              }),
              icon: const Icon(Icons.close),
            ),
          ],
        ),
      ),
    Align(
      alignment: Alignment.centerLeft,
      child: TextButton.icon(
        onPressed: () => setState(
          () => _patterns.add(
            _PatternRow(const LinePattern(match: '', action: 'active')),
          ),
        ),
        icon: const Icon(Icons.add),
        label: const Text('Add pattern'),
      ),
    ),
    const SizedBox(height: 8),
    Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(
          child: TextField(
            controller: _testLine,
            decoration: InputDecoration(
              labelText: 'Try a line from the panel',
              hintText: 'FIRE L1 D012 Kitchen smoke',
              helperText: _testResult,
            ),
            onSubmitted: (_) => _test(),
          ),
        ),
        const SizedBox(width: 8),
        Padding(
          padding: const EdgeInsets.only(top: 8),
          child: OutlinedButton(onPressed: _test, child: const Text('Try')),
        ),
      ],
    ),
  ];

  List<Widget> _mqttFields() => [
    TextField(
      controller: _address,
      // The password says when another broker needs it.
      onChanged: (_) => setState(() {}),
      decoration: const InputDecoration(
        labelText: 'Broker address',
        hintText: 'broker.local:1883',
      ),
    ),
    SwitchListTile(
      contentPadding: EdgeInsets.zero,
      title: const Text('Use TLS'),
      subtitle: const Text('Usually port 8883'),
      value: _tls,
      onChanged: (v) => setState(() => _tls = v),
    ),
    TextField(
      controller: _username,
      onChanged: (_) => setState(() {}),
      decoration: const InputDecoration(labelText: 'User name (optional)'),
    ),
    const SizedBox(height: 12),
    TextField(
      key: const ValueKey('broker-password'),
      controller: _password,
      focusNode: _passwordFocus,
      obscureText: true,
      onChanged: (_) {
        if (_passwordMissing) setState(() => _passwordMissing = false);
      },
      decoration: InputDecoration(
        labelText: _passwordAgain != null ? 'Password (required)' : 'Password',
        helperText:
            _passwordAgain ??
            (widget.current?.passwordSet == true
                ? 'Leave empty to keep the saved password'
                : null),
        helperMaxLines: 2,
        errorText: _passwordMissing ? _passwordAgain : null,
        errorMaxLines: 2,
      ),
    ),
    const SizedBox(height: 12),
    TextField(
      controller: _topics,
      minLines: 2,
      maxLines: 5,
      decoration: const InputDecoration(
        labelText: 'Topics to watch',
        hintText: 'site/sensors/#',
        helperText:
            'One per line. Each topic is a point; messages such as ON, OFF, '
            '1, 0 or {"state": "active"} set it.',
      ),
    ),
    const SizedBox(height: 12),
    _kindField('Points are'),
    const SizedBox(height: 12),
    TextField(
      controller: _publish,
      decoration: const InputDecoration(
        labelText: 'Send server events to (optional)',
        hintText: 'amaxvms',
        helperText: 'Alarms, doors and cameras go out as amaxvms/<event type>',
      ),
    ),
  ];

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: Text(_isNew ? 'Add integration' : 'Edit ${widget.current!.name}'),
      content: SizedBox(
        width: 620,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (_isNew) ...[
                RadioGroup<String>(
                  groupValue: _type,
                  onChanged: (v) => setState(() => _type = v ?? _type),
                  child: Column(
                    children: [
                      for (final e in integrationTypes.entries)
                        RadioListTile<String>(
                          contentPadding: EdgeInsets.zero,
                          value: e.key,
                          secondary: Icon(e.value.$3),
                          title: Text(e.value.$1),
                          subtitle: Text(e.value.$2),
                        ),
                    ],
                  ),
                ),
                const SizedBox(height: 8),
              ],
              TextField(
                controller: _name,
                decoration: const InputDecoration(
                  labelText: 'Name',
                  hintText: 'Main fire panel',
                ),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('On'),
                value: _enabled,
                onChanged: (v) => setState(() => _enabled = v),
              ),
              ...switch (_type) {
                'serial' => _serialFields(theme),
                'mqtt' => _mqttFields(),
                _ => [
                  _kindField('Points are'),
                  const SizedBox(height: 8),
                  Text(
                    'After saving you get a token for the other system to '
                    'send points with.',
                    style: theme.textTheme.bodySmall,
                  ),
                ],
              },
              const SizedBox(height: 12),
              _silentField(),
              if (_error != null) ...[
                const SizedBox(height: 12),
                Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _saving ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _saving || _silentMinutes == null ? null : _save,
          child: Text(_isNew ? 'Add integration' : 'Save'),
        ),
      ],
    );
  }
}

/// Names a point and links it to cameras.
class PointDialog extends StatefulWidget {
  const PointDialog({
    super.key,
    required this.source,
    required this.point,
    this.cameras = const [],
  });

  final AdminSource source;
  final Point point;
  final List<Camera> cameras;

  @override
  State<PointDialog> createState() => _PointDialogState();
}

class _PointDialogState extends State<PointDialog> {
  late final _name = TextEditingController(text: widget.point.name);
  late String _kind = pointKinds.containsKey(widget.point.kind)
      ? widget.point.kind
      : 'other';
  late final Set<int> _cams = {...widget.point.cameras};
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    try {
      final p = widget.point;
      final saved = await widget.source.updatePoint(
        Point(
          id: p.id,
          integrationId: p.integrationId,
          key: p.key,
          name: _name.text.trim(),
          kind: _kind,
          cameras: _cams.toList(),
          state: p.state,
          text: p.text,
          changed: p.changed,
        ),
      );
      if (mounted) Navigator.pop(context, saved);
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text('Point ${widget.point.key}'),
    content: SizedBox(
      width: 420,
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            TextField(
              controller: _name,
              decoration: const InputDecoration(
                labelText: 'Name',
                hintText: 'Kitchen smoke detector',
              ),
            ),
            const SizedBox(height: 12),
            DropdownButtonFormField<String>(
              initialValue: _kind,
              decoration: const InputDecoration(labelText: 'What it is'),
              items: [
                for (final e in pointKinds.entries)
                  DropdownMenuItem(value: e.key, child: Text(e.value.$1)),
              ],
              onChanged: (v) => setState(() => _kind = v ?? 'other'),
            ),
            const SizedBox(height: 16),
            Text(
              'Cameras that see it',
              style: Theme.of(context).textTheme.titleSmall,
            ),
            Text(
              'Its alarms show on these cameras, and its map icon opens them.',
              style: Theme.of(context).textTheme.bodySmall,
            ),
            for (final c in widget.cameras)
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                value: _cams.contains(c.id),
                title: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                onChanged: (v) => setState(
                  () => v == true ? _cams.add(c.id) : _cams.remove(c.id),
                ),
              ),
            if (_error != null) ...[
              const SizedBox(height: 12),
              Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ],
          ],
        ),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _save, child: const Text('Save')),
    ],
  );
}
