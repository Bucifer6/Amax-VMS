import 'dart:math' as math;
import 'dart:typed_data';
import 'dart:ui' as ui;

import 'package:pdfrx/pdfrx.dart'
    show PdfDocument, PdfImageExt, pdfrxFlutterInitialize;

/// Whether [data] is a PDF file.
bool isPdf(List<int> data) =>
    data.length > 4 &&
    data[0] == 0x25 && // %PDF
    data[1] == 0x50 &&
    data[2] == 0x44 &&
    data[3] == 0x46;

/// Draws the first page of a PDF as a PNG at most [maxSide] pixels on its
/// longer side, on white, so a PDF floor plan can be used as a map.
Future<Uint8List> pdfToPng(Uint8List data, {int maxSide = 4000}) async {
  await pdfrxFlutterInitialize();
  final doc = await PdfDocument.openData(data, sourceName: 'plan.pdf');
  try {
    if (doc.pages.isEmpty) throw const FormatException('The PDF has no pages');
    final page = doc.pages.first;
    final scale = maxSide / math.max(page.width, page.height);
    final rendered = await page.render(
      fullWidth: page.width * scale,
      fullHeight: page.height * scale,
      backgroundColor: 0xFFFFFFFF,
    );
    if (rendered == null) {
      throw const FormatException('The PDF page could not be drawn');
    }
    try {
      final image = await rendered.createImage();
      try {
        final png = await image.toByteData(format: ui.ImageByteFormat.png);
        return png!.buffer.asUint8List();
      } finally {
        image.dispose();
      }
    } finally {
      rendered.dispose();
    }
  } finally {
    await doc.dispose();
  }
}

/// Whether [data] is a PNG or JPEG picture, which the app can show as it is.
bool isPicture(List<int> data) =>
    data.length > 4 &&
    ((data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E) ||
        (data[0] == 0xFF && data[1] == 0xD8));
