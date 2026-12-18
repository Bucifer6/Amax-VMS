import 'dart:async';
import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/live_talk.dart';
import 'package:amax_vms/ui/camera_caps.dart';
import 'package:amax_vms/ui/live_controls.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'ptz_test.dart' show FakePtz, op;

class FakeMic implements Microphone {
  bool allow = true;
  bool running = false;
  int? rate;
  StreamController<Uint8List>? ctl;

  @override
  Future<bool> allowed() async => allow;

  @override
  Future<Stream<Uint8List>> start(int rate) async {
    this.rate = rate;
    running = true;
    ctl = StreamController<Uint8List>();
    return ctl!.stream;
  }

  @override
  Future<void> stop() async {
    running = false;
    unawaited(ctl?.close());
  }
}

class FakeLink implements TalkLink {
  final sent = <int>[];
  final done = Completer<String?>();
  bool closed = false;

  @override
  void send(Uint8List pcm) => sent.addAll(pcm);

  @override
  Future<String?> get ended => done.future;

  @override
  Future<void> close() async {
    closed = true;
    if (!done.isCompleted) done.complete(null);
  }
}

class FakeTalk extends FakePtz implements TalkSource {
  final links = <int, FakeLink>{};
  String? refuse;

  @override
  Future<TalkInfo> talkInfo(int cameraId) async => cameraId == 1
      ? const TalkInfo(supported: true, codec: 'PCMU')
      : const TalkInfo(supported: false, error: 'no speaker');

  @override
  Future<TalkLink> openTalk(int cameraId, {int rate = talkSampleRate}) async {
    if (refuse != null) throw ApiException(502, refuse!);
    return links[cameraId] = FakeLink();
  }
}

void main() {
  test('talks through one camera at a time', () async {
    final mic = FakeMic();
    final talk = LiveTalk(microphone: () => mic);
    final src = FakeTalk();
    final errors = <String>[];

    await talk.toggle(src, 1, onError: errors.add);
    expect(talk.talking(1), isTrue);
    expect(mic.rate, talkSampleRate);
    mic.ctl!.add(Uint8List.fromList([1, 2, 3, 4]));
    await Future<void>.delayed(Duration.zero);
    expect(src.links[1]!.sent, [1, 2, 3, 4]);

    // Another camera stops the first.
    await talk.toggle(src, 2, onError: errors.add);
    expect(src.links[1]!.closed, isTrue);
    expect(talk.talking(2), isTrue);
    expect(talk.on(1), isFalse);

    // Pressing again stops.
    await talk.toggle(src, 2, onError: errors.add);
    expect(talk.state, TalkState.idle);
    expect(src.links[2]!.closed, isTrue);
    expect(mic.running, isFalse);
    expect(errors, isEmpty);
  });

  test('says why the camera ended it', () async {
    final mic = FakeMic();
    final talk = LiveTalk(microphone: () => mic);
    final src = FakeTalk();
    final errors = <String>[];
    await talk.toggle(src, 1, onError: errors.add);
    src.links[1]!.done.complete('the camera closed the sound connection');
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    expect(talk.state, TalkState.idle);
    expect(mic.running, isFalse);
    expect(errors, ['the camera closed the sound connection']);
  });

  test('no microphone, or a refused speaker, says so', () async {
    final mic = FakeMic()..allow = false;
    final talk = LiveTalk(microphone: () => mic);
    final src = FakeTalk();
    final errors = <String>[];
    await talk.toggle(src, 1, onError: errors.add);
    expect(talk.state, TalkState.idle);
    expect(errors.single, contains('microphone'));
    expect(src.links, isEmpty);

    mic.allow = true;
    src.refuse = 'ann is already talking on this camera';
    await talk.toggle(src, 1, onError: errors.add);
    expect(talk.state, TalkState.idle);
    expect(errors.last, 'ann is already talking on this camera');
    expect(mic.running, isFalse);
  });

  test('stops once the camera is no longer on screen', () async {
    final mic = FakeMic();
    final talk = LiveTalk(microphone: () => mic);
    final src = FakeTalk();
    talk.shown(1);
    await talk.toggle(src, 1);
    expect(talk.talking(1), isTrue);
    // A rebuild that puts it back straight away keeps talking.
    talk.hidden(1);
    talk.shown(1);
    await Future<void>.delayed(const Duration(milliseconds: 400));
    expect(talk.talking(1), isTrue);
    talk.hidden(1);
    await Future<void>.delayed(const Duration(milliseconds: 400));
    expect(talk.state, TalkState.idle);
    expect(src.links[1]!.closed, isTrue);
  });

  testWidgets('the camera page has a Talk button for cameras with a speaker', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    CameraCaps.clear();
    final src = FakeTalk();
    final mic = FakeMic();
    // The app's one switch, with a fake microphone.
    final real = LiveTalk.instance;
    final talk = LiveTalk.instance = LiveTalk(microphone: () => mic);
    addTearDown(() => LiveTalk.instance = real);

    Future<Widget> page(int cameraId) async {
      final board = Board(FakeSource());
      await board.refresh();
      return MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: CameraPage(
          board: board,
          user: op,
          cameraId: cameraId,
          actions: VmsActions(
            ptz: src,
            video: (c, s, f) => const ColoredBox(color: Colors.black),
          ),
        ),
      );
    }

    await tester.pumpWidget(await page(2));
    await tester.pumpAndSettle();
    expect(find.byTooltip(TalkButton.startText), findsNothing);

    await tester.pumpWidget(await page(1));
    await tester.pumpAndSettle();
    expect(find.byTooltip(TalkButton.startText), findsOneWidget);
    await tester.tap(find.byTooltip(TalkButton.startText));
    await tester.pump();
    await tester.pump();
    expect(talk.talking(1), isTrue);
    expect(mic.running, isTrue);
    expect(find.byTooltip(TalkButton.stopText), findsOneWidget);
    expect(find.text('Talking'), findsOneWidget);
    await tester.tap(find.byTooltip(TalkButton.stopText));
    await tester.pumpAndSettle();
    expect(talk.state, TalkState.idle);
    expect(find.byTooltip(TalkButton.startText), findsOneWidget);
    expect(mic.running, isFalse);
    expect(src.links[1]!.closed, isTrue);
  });
}
