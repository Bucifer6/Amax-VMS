package embed

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/Bucifer6/amax-vms/server/internal/ort"
)

// Files of the model, in its folder.
const (
	VisionFile    = "siglip2-vision.onnx"
	TextFile      = "siglip2-text.onnx"
	TokenizerFile = "siglip2-tokenizer.json"
	InfoFile      = "siglip2-info.json"
)

// Info describes the exported model: how to prepare its inputs and how
// to read its scores.
type Info struct {
	Model      string    `json:"model"`
	ImageSize  int       `json:"image_size"`
	ImageMean  []float32 `json:"image_mean"`
	ImageStd   []float32 `json:"image_std"`
	TextLength int       `json:"text_length"`
	Lowercase  bool      `json:"lowercase"`
	PadID      int64     `json:"pad_id"`
	// A picture matches words with probability sigmoid(scale x cosine + bias).
	LogitScale float64 `json:"logit_scale"`
	LogitBias  float64 `json:"logit_bias"`
	Dim        int     `json:"dim"`
}

// Model turns pictures and words into embeddings of the same space, unit
// length, so a dot product says how well they match.
type Model struct {
	Info Info

	vision, text *ort.Session
	tok          *Tokenizer
	mu           sync.Mutex // runs take turns: this is background work
}

// Load opens the model in dir with ONNX Runtime.
func Load(rt *ort.Runtime, dir string) (*Model, error) {
	if rt == nil {
		return nil, errors.New("free-text search needs ONNX Runtime, which is not installed")
	}
	read := func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, name)) }
	var m Model
	b, err := read(InfoFile)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m.Info); err != nil {
		return nil, fmt.Errorf("embed: %s: %w", InfoFile, err)
	}
	if m.Info.ImageSize <= 0 || len(m.Info.ImageMean) != 3 || len(m.Info.ImageStd) != 3 || m.Info.TextLength <= 0 {
		return nil, fmt.Errorf("embed: %s is incomplete", InfoFile)
	}
	if b, err = read(TokenizerFile); err != nil {
		return nil, err
	}
	if m.tok, err = LoadTokenizer(b); err != nil {
		return nil, err
	}
	// A quarter of the CPU: indexing catches up when the cameras are quiet.
	threads := max(1, runtime.NumCPU()/4)
	for _, s := range []struct {
		file string
		dst  **ort.Session
	}{{VisionFile, &m.vision}, {TextFile, &m.text}} {
		b, err := read(s.file)
		if err != nil {
			return nil, err
		}
		if *s.dst, err = rt.NewSessionThreads(b, threads); err != nil {
			return nil, fmt.Errorf("embed: %s: %w", s.file, err)
		}
	}
	return &m, nil
}

// Close frees the model.
func (m *Model) Close() {
	m.vision.Close()
	m.text.Close()
}

// Pixels prepares a picture as the model's input: scaled to a square
// (bilinear, as the reference does), RGB planes normalised by the mean
// and spread.
func (m *Model) Pixels(img image.Image) []float32 {
	n := m.Info.ImageSize
	b := img.Bounds()
	out := make([]float32, 3*n*n)
	sx := float64(b.Dx()) / float64(n)
	sy := float64(b.Dy()) / float64(n)
	at := func(x, y int) (float64, float64, float64) {
		x = min(max(x, 0), b.Dx()-1)
		y = min(max(y, 0), b.Dy()-1)
		r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return float64(r >> 8), float64(g >> 8), float64(bl >> 8)
	}
	for y := range n {
		fy := (float64(y)+0.5)*sy - 0.5
		y0 := int(math.Floor(fy))
		wy := fy - float64(y0)
		for x := range n {
			fx := (float64(x)+0.5)*sx - 0.5
			x0 := int(math.Floor(fx))
			wx := fx - float64(x0)
			r00, g00, b00 := at(x0, y0)
			r10, g10, b10 := at(x0+1, y0)
			r01, g01, b01 := at(x0, y0+1)
			r11, g11, b11 := at(x0+1, y0+1)
			mix := func(a, b, c, d float64) float64 {
				return (a*(1-wx)+b*wx)*(1-wy) + (c*(1-wx)+d*wx)*wy
			}
			v := [3]float64{mix(r00, r10, r01, r11), mix(g00, g10, g01, g11), mix(b00, b10, b01, b11)}
			for c := range 3 {
				out[(c*n+y)*n+x] = (float32(math.Round(v[c]))/255 - m.Info.ImageMean[c]) / m.Info.ImageStd[c]
			}
		}
	}
	return out
}

// Image returns a picture's embedding.
func (m *Model) Image(img image.Image) ([]float32, error) {
	n := int64(m.Info.ImageSize)
	return m.run(m.vision, ort.Tensor{Shape: []int64{1, 3, n, n}, F: m.Pixels(img)})
}

// Tokens returns the model's tokens for words.
func (m *Model) Tokens(text string) []int64 {
	if m.Info.Lowercase {
		text = strings.ToLower(text)
	}
	return m.tok.Encode(strings.TrimSpace(text), m.Info.TextLength, m.Info.PadID)
}

// Text returns the embedding of words.
func (m *Model) Text(text string) ([]float32, error) {
	return m.run(m.text, ort.Tensor{Shape: []int64{1, int64(m.Info.TextLength)}, I: m.Tokens(text)})
}

func (m *Model) run(s *ort.Session, in ort.Tensor) ([]float32, error) {
	m.mu.Lock()
	out, err := s.Run([]ort.Tensor{in})
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return out[0].F, nil
}

// Match turns the dot product of a picture's and words' embeddings into
// the model's estimate of how likely the words describe the picture.
func (m *Model) Match(dot float64) float64 {
	return 1 / (1 + math.Exp(-(m.Info.LogitScale*dot + m.Info.LogitBias)))
}

// Pack stores an embedding compactly: its largest magnitude as a float32,
// then each value as a signed byte of that scale. 768 values take 772
// bytes, and a dot product loses well under 1% to the rounding.
func Pack(v []float32) []byte {
	var big float32
	for _, x := range v {
		big = max(big, float32(math.Abs(float64(x))))
	}
	out := make([]byte, 4+len(v))
	binary.LittleEndian.PutUint32(out, math.Float32bits(big))
	if big == 0 {
		return out
	}
	for i, x := range v {
		out[4+i] = byte(int8(math.Round(float64(x / big * 127))))
	}
	return out
}

// Unpack reverses Pack.
func Unpack(b []byte) []float32 {
	if len(b) < 4 {
		return nil
	}
	big := math.Float32frombits(binary.LittleEndian.Uint32(b))
	out := make([]float32, len(b)-4)
	for i, q := range b[4:] {
		out[i] = float32(int8(q)) * big / 127
	}
	return out
}

// Dot multiplies two embeddings; a packed one is read in place.
func Dot(a []float32, packed []byte) float64 {
	if len(packed) != 4+len(a) {
		return 0
	}
	big := math.Float32frombits(binary.LittleEndian.Uint32(packed))
	var s float32
	for i, q := range packed[4:] {
		s += a[i] * float32(int8(q))
	}
	return float64(s * big / 127)
}
