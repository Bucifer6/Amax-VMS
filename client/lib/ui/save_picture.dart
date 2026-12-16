import 'dart:math' as math;
import 'dart:typed_data';
import 'dart:ui' as ui;

import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import 'file_dialogs.dart';
import 'privacy.dart';
import 'turned_picture.dart';

/// The line along the bottom of a saved picture: the camera, when, and
/// who saved it, as "Car park · 15/12/2026 15:11:52 · lee".
String pictureStamp(String camera, DateTime at, String user) {
  String two(int n) => '$n'.padLeft(2, '0');
  final when =
      '${two(at.day)}/${two(at.month)}/${at.year} '
      '${two(at.hour)}:${two(at.minute)}:${two(at.second)}';
  return [camera, when, if (user.isNotEmpty) user].join(' · ');
}

/// The file name offered for a picture of [camera] taken [at].
String pictureFileName(String camera, DateTime at) {
  String two(int n) => '$n'.padLeft(2, '0');
  final safe = camera.replaceAll(RegExp(r'[^A-Za-z0-9_-]+'), '-');
  return '${safe.isEmpty ? 'camera' : safe}_'
      '${at.year}-${two(at.month)}-${two(at.day)}_'
      '${two(at.hour)}-${two(at.minute)}-${two(at.second)}.png';
}

/// A picture as the app shows the camera: [bytes] (a PNG or JPEG frame as
/// the camera sends it) with the privacy [zones] covered, turned
/// clockwise by [turn], and [stamp] written along the bottom. Returns a
/// PNG.
Future<Uint8List> stampPicture(
  Uint8List bytes, {
  required String stamp,
  List<Zone> zones = const [],
  int turn = 0,
}) async {
  final codec = await ui.instantiateImageCodec(bytes);
  final ui.Image image;
  try {
    image = (await codec.getNextFrame()).image;
  } finally {
    codec.dispose();
  }
  final w = image.width.toDouble(), h = image.height.toDouble();
  final quarters = TurnedPicture.quarters(turn);
  final sideways = quarters.isOdd;
  final ow = sideways ? h : w, oh = sideways ? w : h;
  final recorder = ui.PictureRecorder();
  final canvas = Canvas(recorder);
  canvas
    ..save()
    ..translate(ow / 2, oh / 2)
    ..rotate(quarters * math.pi / 2)
    ..translate(-w / 2, -h / 2)
    ..drawImage(image, Offset.zero, Paint());
  // The zones are on the camera's own picture, so they turn with it.
  final black = Paint()..color = const Color(0xFF000000);
  for (final z in zones) {
    if (z.points.length < 3) continue;
    canvas.drawPath(
      Path()..addPolygon([
        for (final p in z.points) Offset(p.dx * w, p.dy * h),
      ], true),
      black,
    );
  }
  canvas.restore();
  final size = math.max(12.0, oh / 32);
  final pad = size / 2;
  final text = TextPainter(
    text: TextSpan(
      text: stamp,
      style: TextStyle(color: const Color(0xFFFFFFFF), fontSize: size),
    ),
    textDirection: TextDirection.ltr,
    maxLines: 1,
    ellipsis: '…',
  )..layout(maxWidth: math.max(0, ow - pad * 2));
  final band = text.height + pad * 2;
  canvas.drawRect(
    Rect.fromLTWH(0, oh - band, ow, band),
    Paint()..color = const Color(0xB3000000),
  );
  text.paint(canvas, Offset(pad, oh - band + pad));
  text.dispose();
  final picture = recorder.endRecording();
  final out = await picture.toImage(ow.round(), oh.round());
  picture.dispose();
  image.dispose();
  try {
    final data = await out.toByteData(format: ui.ImageByteFormat.png);
    return data!.buffer.asUint8List();
  } finally {
    out.dispose();
  }
}

/// Saves the picture a live tile shows of [camera]: the [frame] on screen
/// when the player can give it, else a [snapshot] from the server. It
/// covers the privacy zones, turns it as the tile does, stamps it with
/// the camera, the time and [user], and offers it as a PNG. Once it is
/// saved, [audit] tells the server (an older server that has no record
/// for it answers 404, and the picture is saved all the same).
Future<void> saveTilePicture(
  BuildContext context, {
  required Camera camera,
  required String user,
  required Future<Uint8List?> Function() frame,
  Future<Uint8List> Function()? snapshot,
  Future<void> Function(DateTime at)? audit,
  DateTime Function() now = DateTime.now,
  Future<String?> Function(String name, Uint8List bytes)? save,
}) async {
  final messenger = ScaffoldMessenger.maybeOf(context);
  void say(String text) => messenger
    ?..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));
  final name = camera.name.isEmpty ? 'Camera ${camera.id}' : camera.name;
  final at = now();
  Uint8List? bytes;
  try {
    bytes = await frame();
  } catch (_) {
    // No frame from the player: ask the server instead.
  }
  if (bytes == null && snapshot != null) {
    try {
      bytes = await snapshot();
    } catch (_) {
      // Said below.
    }
  }
  if (bytes == null) {
    say("Couldn't take a picture of $name. Try again once the video shows.");
    return;
  }
  final Uint8List png;
  try {
    png = await stampPicture(
      bytes,
      stamp: pictureStamp(name, at, user),
      zones: appPrivacyZones(camera),
      turn: camera.turn,
    );
  } catch (_) {
    say("Couldn't read the picture from $name.");
    return;
  }
  final String? where;
  try {
    where = await (save ?? _savePng)(pictureFileName(name, at), png);
  } on SaveFailed catch (e) {
    say(e.message);
    return;
  } catch (_) {
    say("Couldn't save the picture of $name.");
    return;
  }
  if (where == null) return; // cancelled
  if (audit != null) {
    try {
      await audit(at);
    } catch (_) {
      // An older server keeps no record of saved pictures.
    }
  }
  say('Saved a picture of $name.');
}

Future<String?> _savePng(String name, Uint8List bytes) => saveMadeFile(
  name,
  bytes,
  mimeType: 'image/png',
  type: const XTypeGroup(label: 'PNG pictures', extensions: ['png']),
);
