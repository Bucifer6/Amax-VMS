package embed

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // object pictures are JPEGs
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/ort"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// DefaultSource is where the model files are published: a release of the
// Amax VMS repository, made by .github/workflows/ai-models.yml.
const DefaultSource = "https://github.com/Bucifer6/Amax-VMS/releases/download/ai-models-siglip2-1/"

// Files are the model's files, downloaded together.
var Files = []string{VisionFile, TextFile, TokenizerFile, InfoFile}

// Store is what the service needs from the database.
type Store interface {
	ObjectsToEmbed(ctx context.Context, limit int) ([]store.Object, error)
	SetObjectEmbedding(ctx context.Context, id int64, emb []byte) error
	EmbeddingCounts(ctx context.Context) (done, waiting int64, err error)
}

// Status says whether free-text search is ready, for the app.
type Status struct {
	// State is off (no ONNX Runtime), missing, downloading, loading,
	// ready or failed.
	State string `json:"state"`
	// Done and Total count downloaded bytes while downloading.
	Done  int64  `json:"done,omitempty"`
	Total int64  `json:"total,omitempty"`
	Error string `json:"error,omitempty"`
	// Indexed and Waiting count objects the model has and hasn't looked at.
	Indexed int64 `json:"indexed"`
	Waiting int64 `json:"waiting"`
}

// Service downloads the search model when asked, loads it, and looks at
// every object's picture in the background.
type Service struct {
	Dir     string
	Source  string // base URL of the files; DefaultSource when empty
	Runtime *ort.Runtime
	Store   Store
	Log     *slog.Logger
	Client  *http.Client

	mu     sync.Mutex
	status Status
	model  *Model
	busy   bool
}

// Model returns the loaded model, or nil until it is ready.
func (s *Service) Model() *Model {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.model
}

// Status reports the state, with the indexing counts.
func (s *Service) Status(ctx context.Context) Status {
	s.mu.Lock()
	st := s.status
	s.mu.Unlock()
	if st.State == "" {
		st.State = "missing"
	}
	if s.Runtime == nil {
		st.State = "off"
	}
	st.Indexed, st.Waiting, _ = s.Store.EmbeddingCounts(ctx)
	return st
}

func (s *Service) set(f func(*Status)) {
	s.mu.Lock()
	f(&s.status)
	s.mu.Unlock()
}

func (s *Service) present() bool {
	for _, f := range Files {
		if _, err := os.Stat(filepath.Join(s.Dir, f)); err != nil {
			return false
		}
	}
	return true
}

// Run loads the model if it was downloaded before, then indexes objects
// until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if s.Runtime != nil && s.present() {
		s.load()
	}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for s.indexSome(ctx) {
			if ctx.Err() != nil {
				return
			}
		}
	}
}

func (s *Service) load() {
	s.set(func(st *Status) { *st = Status{State: "loading"} })
	m, err := Load(s.Runtime, s.Dir)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.status = Status{State: "failed", Error: err.Error()}
		s.Log.Warn("free-text search model could not be loaded", "err", err)
		return
	}
	s.model = m
	s.status = Status{State: "ready"}
	s.Log.Info("free-text search model loaded", "model", m.Info.Model)
}

// indexSome looks at a few objects and reports whether there may be more.
func (s *Service) indexSome(ctx context.Context) bool {
	m := s.Model()
	if m == nil {
		return false
	}
	list, err := s.Store.ObjectsToEmbed(ctx, 8)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Warn("search index: cannot list objects", "err", err)
		}
		return false
	}
	for _, o := range list {
		var emb []byte
		if img, _, err := image.Decode(bytes.NewReader(o.Picture)); err == nil {
			v, err := m.Image(img)
			if err != nil {
				s.Log.Warn("search index: model failed", "object", o.ID, "err", err)
				return false
			}
			emb = Pack(v)
		}
		if err := s.Store.SetObjectEmbedding(ctx, o.ID, emb); err != nil {
			return false
		}
	}
	return len(list) == 8
}

// Download fetches the model files in the background, checks them
// against the release's SHA256SUMS, and loads the model.
func (s *Service) Download() error {
	if s.Runtime == nil {
		return errors.New("free-text search needs ONNX Runtime, which is not installed beside the server")
	}
	s.mu.Lock()
	if s.busy || s.model != nil {
		s.mu.Unlock()
		return nil
	}
	s.busy = true
	s.status = Status{State: "downloading"}
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.busy = false
			s.mu.Unlock()
		}()
		if err := s.fetch(context.Background()); err != nil {
			s.Log.Warn("free-text search model download failed", "err", err)
			s.set(func(st *Status) { *st = Status{State: "failed", Error: err.Error()} })
			return
		}
		s.load()
	}()
	return nil
}

func (s *Service) fetch(ctx context.Context) error {
	src := s.Source
	if src == "" {
		src = DefaultSource
	}
	if !strings.HasSuffix(src, "/") {
		src += "/"
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Minute}
	}
	get := func(name string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src+name, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, fmt.Errorf("%s: the server answered %s", name, res.Status)
		}
		return res, nil
	}
	res, err := get("SHA256SUMS")
	if err != nil {
		return err
	}
	sums := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(res.Body, 1<<16))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 {
			sums[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	res.Body.Close()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	for _, name := range Files {
		want := sums[name]
		if want == "" {
			return fmt.Errorf("%s is not in SHA256SUMS", name)
		}
		dst := filepath.Join(s.Dir, name)
		if have, err := fileHash(dst); err == nil && have == want {
			continue
		}
		res, err := get(name)
		if err != nil {
			return err
		}
		s.set(func(st *Status) { st.Total += max(res.ContentLength, 0) })
		tmp := dst + ".part"
		f, err := os.Create(tmp)
		if err != nil {
			res.Body.Close()
			return err
		}
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(f, h, progress{s}), res.Body)
		res.Body.Close()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(tmp)
			return fmt.Errorf("%s: %w", name, err)
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			os.Remove(tmp)
			return fmt.Errorf("%s is damaged (checksum differs)", name)
		}
		if err := os.Rename(tmp, dst); err != nil {
			return err
		}
	}
	return nil
}

type progress struct{ s *Service }

func (p progress) Write(b []byte) (int, error) {
	p.s.set(func(st *Status) { st.Done += int64(len(b)) })
	return len(b), nil
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
