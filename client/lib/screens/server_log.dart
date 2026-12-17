import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../state/poll.dart';

/// The server's recent log, including the media server's lines about
/// cameras and live video, with a filter and a copy button.
class ServerLogPage extends StatefulWidget {
  const ServerLogPage({super.key, required this.source});

  final ServerLogSource source;

  @override
  State<ServerLogPage> createState() => _ServerLogPageState();
}

class _ServerLogPageState extends State<ServerLogPage> {
  final _filter = TextEditingController();
  final _scroll = ScrollController();
  List<String> _lines = const [];
  String? _error;
  bool _loading = true;
  bool _follow = true;

  /// Follows the log while the page can be seen: not while it is hidden
  /// behind another page or the app is in the background.
  late final PollWhileSeen _poll;
  Timer? _typing;

  /// Quick filters for the usual questions.
  static const _quick = [
    ('Problems', 'level=WARN'),
    ('Errors', 'ERR'),
    ('Live video', 'WebRTC'),
    ('Cameras', 'camera'),
  ];

  @override
  void initState() {
    super.initState();
    _load();
    _poll = PollWhileSeen(const Duration(seconds: 5), () {
      if (_follow) _load(quiet: true);
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _poll.onScreen(TickerMode.valuesOf(context).enabled);
  }

  @override
  void dispose() {
    _poll.dispose();
    _typing?.cancel();
    _filter.dispose();
    _scroll.dispose();
    super.dispose();
  }

  Future<void> _load({bool quiet = false}) async {
    if (!quiet) setState(() => _loading = true);
    try {
      final lines = await widget.source.serverLog(
        lines: 1000,
        filter: _filter.text,
      );
      if (!mounted) return;
      final atEnd =
          !_scroll.hasClients ||
          _scroll.position.pixels >= _scroll.position.maxScrollExtent - 40;
      setState(() {
        _lines = lines;
        _error = null;
        _loading = false;
      });
      if (atEnd) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (_scroll.hasClients) {
            _scroll.jumpTo(_scroll.position.maxScrollExtent);
          }
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = '$e';
          _loading = false;
        });
      }
    }
  }

  void _setFilter(String text) {
    _filter.text = text;
    _load();
  }

  Future<void> _copy() async {
    await Clipboard.setData(ClipboardData(text: _lines.join('\n')));
    if (mounted) {
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text('Copied ${_lines.length} lines.')));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      appBar: AppBar(
        title: const Text('Server log'),
        actions: [
          IconButton(
            tooltip: _follow ? 'Stop updating' : 'Keep updating',
            onPressed: () => setState(() => _follow = !_follow),
            icon: Icon(_follow ? Icons.pause : Icons.play_arrow),
          ),
          IconButton(
            tooltip: 'Refresh',
            onPressed: _load,
            icon: const Icon(Icons.refresh),
          ),
          IconButton(
            tooltip: 'Copy all',
            onPressed: _lines.isEmpty ? null : _copy,
            icon: const Icon(Icons.copy),
          ),
        ],
      ),
      body: Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
            child: TextField(
              controller: _filter,
              decoration: InputDecoration(
                prefixIcon: const Icon(Icons.search),
                hintText: 'Show only lines containing…',
                border: const OutlineInputBorder(),
                isDense: true,
                suffixIcon: _filter.text.isEmpty
                    ? null
                    : IconButton(
                        tooltip: 'Clear',
                        onPressed: () => _setFilter(''),
                        icon: const Icon(Icons.clear),
                      ),
              ),
              onChanged: (_) {
                _typing?.cancel();
                _typing = Timer(const Duration(milliseconds: 400), _load);
                setState(() {});
              },
            ),
          ),
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
            child: Row(
              children: [
                for (final (label, text) in _quick)
                  Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: FilterChip(
                      label: Text(label),
                      selected: _filter.text == text,
                      onSelected: (on) => _setFilter(on ? text : ''),
                    ),
                  ),
              ],
            ),
          ),
          if (_loading) const LinearProgressIndicator(minHeight: 2),
          Expanded(
            child: _error != null
                ? Center(
                    child: Padding(
                      padding: const EdgeInsets.all(24),
                      child: Text('Could not read the log: $_error'),
                    ),
                  )
                : _lines.isEmpty && !_loading
                ? const Center(child: Text('No matching log lines.'))
                : Scrollbar(
                    controller: _scroll,
                    child: SelectionArea(
                      child: ListView.builder(
                        controller: _scroll,
                        padding: const EdgeInsets.fromLTRB(16, 8, 16, 16),
                        itemCount: _lines.length,
                        itemBuilder: (context, i) {
                          final line = _lines[i];
                          final bad =
                              line.contains('level=ERROR') ||
                              line.contains(' ERR ');
                          final warn =
                              line.contains('level=WARN') ||
                              line.contains(' WAR ');
                          return Text(
                            line,
                            style: theme.textTheme.bodySmall?.copyWith(
                              fontFamily: 'monospace',
                              fontFamilyFallback: const [
                                'Consolas',
                                'Menlo',
                                'Courier New',
                              ],
                              color: bad
                                  ? theme.colorScheme.error
                                  : warn
                                  ? theme.colorScheme.tertiary
                                  : null,
                            ),
                          );
                        },
                      ),
                    ),
                  ),
          ),
        ],
      ),
    );
  }
}
