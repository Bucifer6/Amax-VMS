package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// tray-icon.png is the Amax mark at 32x32, for the server's tray icon.
//
//go:embed tray-icon.png
var trayPNG []byte

// Colours of the dot on the tray icon for each server state.
var (
	dotRunning = color.RGBA{0x2e, 0xb8, 0x5c, 0xff}
	dotBusy    = color.RGBA{0xe8, 0xa3, 0x17, 0xff}
	dotStopped = color.RGBA{0xd9, 0x3a, 0x2e, 0xff}
)

// trayIcon returns the Amax mark with a status dot in its lower right
// corner, as a Windows .ico file.
func trayIcon(dot color.RGBA) []byte {
	src, err := png.Decode(bytes.NewReader(trayPNG))
	if err != nil {
		src = image.NewRGBA(image.Rect(0, 0, 32, 32))
	}
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	// A dot of radius 7 with a dark edge, centred at (24, 24).
	cx, cy := 24.0, 24.0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := dx*dx + dy*dy
			switch {
			case d <= 5.5*5.5:
				img.SetRGBA(x, y, dot)
			case d <= 7.5*7.5:
				img.SetRGBA(x, y, color.RGBA{0x14, 0x14, 0x14, 0xff})
			}
		}
	}
	return encodeICO(img)
}

// encodeICO writes a 32-bit image as a one-image .ico file in the classic
// bitmap form, which every Windows version loads.
func encodeICO(img *image.RGBA) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	maskRow := ((w + 31) / 32) * 4
	pixels := w * h * 4
	dataLen := 40 + pixels + maskRow*h
	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	// ICONDIR and one ICONDIRENTRY.
	le(uint16(0))
	le(uint16(1))
	le(uint16(1))
	b.WriteByte(byte(w))
	b.WriteByte(byte(h))
	b.WriteByte(0) // no palette
	b.WriteByte(0)
	le(uint16(1))  // planes
	le(uint16(32)) // bits per pixel
	le(uint32(dataLen))
	le(uint32(6 + 16))
	// BITMAPINFOHEADER; the height counts the colour and mask halves.
	le(uint32(40))
	le(int32(w))
	le(int32(h * 2))
	le(uint16(1))
	le(uint16(32))
	le(uint32(0)) // BI_RGB
	le(uint32(pixels + maskRow*h))
	le(int32(0))
	le(int32(0))
	le(uint32(0))
	le(uint32(0))
	// Pixels bottom row first, as BGRA.
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	// The AND mask: all zero, the alpha channel says what shows.
	b.Write(make([]byte, maskRow*h))
	return b.Bytes()
}
