import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';

// errorText comes from the API client.

/// Lists the action buttons for a camera's tile ([cameraId]) or, with 0,
/// every button, and runs the one the operator presses.
Future<void> showActionButtons(
  BuildContext context,
  ActionSource source, {
  int cameraId = 0,
  String cameraName = '',
}) async {
  final messenger = ScaffoldMessenger.of(context);
  List<ActionButton> list;
  try {
    list = await source.buttons();
  } catch (e) {
    messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    return;
  }
  if (cameraId != 0) {
    list = [
      for (final b in list)
        if (b.siteWide || b.cameras.contains(cameraId)) b,
    ];
  }
  if (!context.mounted) return;
  final picked = await showDialog<ActionButton>(
    context: context,
    builder: (context) => AlertDialog(
      title: Text(
        cameraName.isEmpty ? 'Action buttons' : 'Action buttons: $cameraName',
      ),
      content: SizedBox(
        width: 380,
        child: list.isEmpty
            ? const Text(
                'No buttons yet. An admin adds them in Settings > Rules, '
                'with the event “An operator presses its button”.',
              )
            : Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final b in list)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 8),
                      child: FilledButton.tonalIcon(
                        key: ValueKey('action-button-${b.id}'),
                        onPressed: () => Navigator.pop(context, b),
                        icon: Icon(
                          b.siteWide
                              ? Icons.campaign_outlined
                              : Icons.touch_app,
                        ),
                        label: Text(b.name),
                      ),
                    ),
                ],
              ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    ),
  );
  if (picked == null) return;
  try {
    await source.pressButton(picked.id, cameraId: cameraId);
    messenger.showSnackBar(SnackBar(content: Text('Done: ${picked.name}')));
  } catch (e) {
    messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
  }
}
