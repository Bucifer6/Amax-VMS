import 'dart:io' show Platform;

import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:material_ui/material_ui.dart';
import 'package:mobile_scanner/mobile_scanner.dart';

import '../api/relay.dart';

/// Whether this device can scan a server's QR code with its camera.
bool get canScanQr => !kIsWeb && (Platform.isAndroid || Platform.isIOS);

/// Opens the camera to scan a server's QR code; returns its link, or null.
typedef QrScanner = Future<String?> Function(BuildContext context);

/// Scans with the phone's camera.
Future<String?> scanServerQr(BuildContext context) => Navigator.of(context)
    .push<String>(MaterialPageRoute(builder: (_) => const ScanServerPage()));

/// The camera view that reads a server's QR code from its Remote access
/// page.
class ScanServerPage extends StatefulWidget {
  const ScanServerPage({super.key});

  @override
  State<ScanServerPage> createState() => _ScanServerPageState();
}

class _ScanServerPageState extends State<ScanServerPage> {
  final _controller = MobileScannerController(
    formats: const [BarcodeFormat.qrCode],
    detectionSpeed: DetectionSpeed.noDuplicates,
  );
  bool _done = false;
  String? _wrong;

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _found(BarcodeCapture capture) {
    if (_done) return;
    for (final b in capture.barcodes) {
      final text = b.rawValue ?? '';
      if (PairLink.parse(text) != null) {
        _done = true;
        Navigator.pop(context, text);
        return;
      }
      if (text.isNotEmpty) {
        setState(
          () => _wrong =
              'That is not a server\'s code. Open Settings, System, Remote '
              'access on the server and scan the code there.',
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      backgroundColor: Colors.black,
      appBar: AppBar(
        title: const Text('Scan the server\'s code'),
        backgroundColor: Colors.black,
        foregroundColor: Colors.white,
      ),
      body: Stack(
        fit: StackFit.expand,
        children: [
          MobileScanner(
            controller: _controller,
            onDetect: _found,
            errorBuilder: (context, error) => Center(
              child: Padding(
                padding: const EdgeInsets.all(24),
                child: Text(
                  error.errorCode == MobileScannerErrorCode.permissionDenied
                      ? 'Watchglass needs the camera to scan the code. Allow '
                            'it in the phone\'s settings, or type the remote '
                            'address instead.'
                      : 'The camera did not start: ${error.errorCode.name}',
                  style: const TextStyle(color: Colors.white),
                  textAlign: TextAlign.center,
                ),
              ),
            ),
          ),
          // A frame to aim with.
          Center(
            child: Container(
              width: 240,
              height: 240,
              decoration: BoxDecoration(
                border: Border.all(color: Colors.white, width: 3),
                borderRadius: BorderRadius.circular(16),
              ),
            ),
          ),
          Positioned(
            left: 16,
            right: 16,
            bottom: 32,
            child: Card(
              child: Padding(
                padding: const EdgeInsets.all(16),
                child: Text(
                  _wrong ??
                      'On the server, open Settings, System, Remote access, '
                          'and point the camera at the QR code.',
                  style: _wrong == null
                      ? theme.textTheme.bodyMedium
                      : theme.textTheme.bodyMedium?.copyWith(
                          color: theme.colorScheme.error,
                        ),
                  textAlign: TextAlign.center,
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}
