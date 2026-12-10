package detect

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/ort"
)

// Site runs the built-in detector and, once one is installed, a model
// trained on the site's own pictures, such as one that finds forklifts.
// It is safe for concurrent use.
type Site struct {
	Base    analytics.Detector
	Dir     string // where the site model is kept
	Runtime *ort.Runtime

	mu    sync.RWMutex
	model *YOLOX
	info  SiteInfo
	err   string // the site model's last failure
}

// SiteInfo describes a site model: detector.json in the training kit's
// output.
type SiteInfo struct {
	Classes []string  `json:"classes"`
	Trained time.Time `json:"trained_at,omitzero"`
	// Pictures is how many labelled pictures it learned from.
	Pictures int `json:"pictures,omitempty"`
	// Epochs and MAP are from training, for the system page.
	Epochs int     `json:"epochs,omitempty"`
	MAP    float64 `json:"map50,omitempty"`
}

// SiteStatus is what the system page shows.
type SiteStatus struct {
	Installed bool     `json:"installed"`
	Info      SiteInfo `json:"info"`
	Engine    string   `json:"engine,omitempty"`
	Error     string   `json:"error,omitempty"`
}

const (
	siteModel = "detector.onnx"
	siteInfo  = "detector.json"
)

// MaxSiteModel bounds an uploaded site model.
const MaxSiteModel = 200 << 20

var siteClass = regexp.MustCompile(`^[a-z0-9][a-z0-9 '_-]{0,39}$`)

// Load loads the installed site model, if there is one.
func (s *Site) Load() error {
	onnx, err := os.ReadFile(filepath.Join(s.Dir, siteModel))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir, siteInfo))
	if err != nil {
		return err
	}
	return s.use(onnx, raw)
}

func (s *Site) use(onnx, rawInfo []byte) error {
	var info SiteInfo
	if err := json.Unmarshal(rawInfo, &info); err != nil {
		return fmt.Errorf("detector.json: %w", err)
	}
	for _, c := range info.Classes {
		if !siteClass.MatchString(c) {
			return fmt.Errorf("class %q: a class is 1 to 40 lower-case letters, digits, spaces, hyphens or apostrophes", c)
		}
	}
	m, err := NewSiteModel(s.Runtime, onnx, info.Classes)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.model, s.info, s.err = m, info, ""
	s.mu.Unlock()
	return nil
}

// Install checks and installs a site model from the training kit's zip
// (detector.onnx and detector.json), replacing any other.
func (s *Site) Install(zipped []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return errors.New("that is not a zip file")
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		name := filepath.Base(f.Name)
		if name != siteModel && name != siteInfo {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, MaxSiteModel+1))
		rc.Close()
		if err != nil {
			return err
		}
		if len(b) > MaxSiteModel {
			return errors.New("the model is too big")
		}
		files[name] = b
	}
	if files[siteModel] == nil || files[siteInfo] == nil {
		return errors.New("the zip needs detector.onnx and detector.json, as the training kit makes them")
	}
	if err := s.use(files[siteModel], files[siteInfo]); err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(s.Dir, name+".part"), b, 0o600); err != nil {
			return err
		}
	}
	for name := range files {
		if err := os.Rename(filepath.Join(s.Dir, name+".part"), filepath.Join(s.Dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// Remove uninstalls the site model; the built-in detector carries on.
func (s *Site) Remove() error {
	s.mu.Lock()
	s.model, s.info, s.err = nil, SiteInfo{}, ""
	s.mu.Unlock()
	for _, name := range []string{siteModel, siteInfo} {
		if err := os.Remove(filepath.Join(s.Dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Status says whether a site model is installed and what it finds.
func (s *Site) Status() SiteStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := SiteStatus{Installed: s.model != nil, Info: s.info, Error: s.err}
	if s.model != nil {
		st.Engine = s.model.Engine
	}
	if st.Info.Classes == nil {
		st.Info.Classes = []string{}
	}
	return st
}

// Classes are the site model's classes, which are also the kinds of the
// alarms it raises.
func (s *Site) Classes() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.info.Classes
}

// Detect implements analytics.Detector: the built-in detector's finds,
// then the site model's. A site model failure leaves the built-in
// detector's finds, and shows on the system page.
func (s *Site) Detect(ctx context.Context, img image.Image) ([]analytics.Detection, error) {
	out, err := s.Base.Detect(ctx, img)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	m := s.model
	s.mu.RUnlock()
	if m == nil {
		return out, nil
	}
	more, err := m.Detect(ctx, img)
	if err != nil {
		if ctx.Err() == nil {
			s.mu.Lock()
			s.err = err.Error()
			s.mu.Unlock()
		}
		return out, nil
	}
	return append(out, more...), nil
}
