import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('detections need no acknowledgement; tampering does', () {
    Alarm a(String kind) =>
        Alarm(id: 1, cameraId: 1, kind: kind, started: DateTime(2026));
    for (final k in ['person', 'vehicle', 'object', 'motion']) {
      expect(a(k).needsAck, isFalse, reason: k);
    }
    for (final k in ['tamper', 'input']) {
      expect(a(k).needsAck, isTrue, reason: k);
    }
  });

  test('every kind has its own label and icon', () {
    final labels = {for (final k in alarmKinds) alarmKindLabel(k)};
    final icons = {for (final k in alarmKinds) alarmKindIcon(k)};
    expect(labels, hasLength(alarmKinds.length));
    expect(icons, hasLength(alarmKinds.length));
    expect(alarmKindLabel('person'), 'Person');
    expect(alarmKindLabel('object'), 'Detection');
  });

  test('technical video source tokens are not shown', () {
    for (final s in [
      'VideoSource_1',
      'VideoSourceToken',
      'vs1',
      'Source',
      'VideoSourceConfigurationToken_0',
      '',
    ]) {
      expect(alarmSourceLabel(s), '', reason: s);
    }
    for (final s in ['Zone 7', 'Front door', 'Fence west', 'Z7']) {
      expect(alarmSourceLabel(s), s);
    }
  });
}
