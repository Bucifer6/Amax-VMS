import 'dart:io' show Platform;

import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';
import 'package:webview_flutter/webview_flutter.dart';
import 'package:webview_flutter_windows/webview_flutter_windows.dart' as win;

/// Shows a web page inside a live tile: with Edge WebView2 on Windows, the
/// system web view on Android, iOS and macOS, and elsewhere (Linux) a card
/// that opens the page in the browser.
Widget platformWebPage(BuildContext context, String url) {
  if (kIsWeb) return WebPageFallback(url: url);
  if (Platform.isWindows) return _WindowsPage(key: ValueKey(url), url: url);
  if (Platform.isAndroid || Platform.isIOS || Platform.isMacOS) {
    return _SystemPage(key: ValueKey(url), url: url);
  }
  return WebPageFallback(url: url);
}

/// In place of a page this app can't show inside a tile: its address and
/// a button that opens it in the browser.
class WebPageFallback extends StatelessWidget {
  const WebPageFallback({super.key, required this.url, this.reason = ''});

  final String url;
  final String reason;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return ColoredBox(
      color: scheme.surfaceContainer,
      child: Center(
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(Icons.language, color: scheme.onSurfaceVariant),
              const SizedBox(height: 6),
              Text(
                url,
                textAlign: TextAlign.center,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
              if (reason.isNotEmpty) ...[
                const SizedBox(height: 4),
                Text(
                  reason,
                  textAlign: TextAlign.center,
                  style: TextStyle(color: scheme.onSurfaceVariant),
                ),
              ],
              const SizedBox(height: 8),
              OutlinedButton.icon(
                onPressed: () => launchUrl(
                  Uri.parse(url),
                  mode: LaunchMode.externalApplication,
                ),
                icon: const Icon(Icons.open_in_new),
                label: const Text('Open in browser'),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _SystemPage extends StatefulWidget {
  const _SystemPage({super.key, required this.url});

  final String url;

  @override
  State<_SystemPage> createState() => _SystemPageState();
}

class _SystemPageState extends State<_SystemPage> {
  late final _controller = WebViewController()
    ..setJavaScriptMode(JavaScriptMode.unrestricted)
    ..loadRequest(Uri.parse(widget.url));

  @override
  Widget build(BuildContext context) => WebViewWidget(controller: _controller);
}

class _WindowsPage extends StatefulWidget {
  const _WindowsPage({super.key, required this.url});

  final String url;

  @override
  State<_WindowsPage> createState() => _WindowsPageState();
}

class _WindowsPageState extends State<_WindowsPage> {
  final _controller = win.WebviewController();
  bool _ready = false;
  String _error = '';

  @override
  void initState() {
    super.initState();
    _start();
  }

  Future<void> _start() async {
    try {
      await _controller.initialize();
      await _controller.loadUrl(widget.url);
      if (mounted) setState(() => _ready = true);
    } catch (e) {
      // No WebView2 runtime: offer the browser instead.
      if (mounted) {
        setState(
          () => _error =
              'This PC cannot show web pages in a tile '
              '(Microsoft Edge WebView2 is missing).',
        );
      }
    }
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (_error.isNotEmpty) {
      return WebPageFallback(url: widget.url, reason: _error);
    }
    if (!_ready) return const Center(child: CircularProgressIndicator());
    return win.Webview(_controller);
  }
}
