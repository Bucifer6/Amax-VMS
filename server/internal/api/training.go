package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // training pictures are JPEG or PNG
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/detect"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// SiteModel is the detector trained on the site's own pictures.
type SiteModel interface {
	Status() detect.SiteStatus
	Install(zipped []byte) error
	Remove() error
}

// maxTrainingPicture bounds an uploaded training picture.
const maxTrainingPicture = 8 << 20

// listTraining lists the training pictures (without the pictures) and how
// many boxes each class has.
func (s *Server) listTraining(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.TrainingPictures(r.Context(), false)
	if err != nil {
		s.internalError(w, "list training pictures", err)
		return
	}
	counts := map[string]int{}
	for _, p := range list {
		for _, b := range p.Boxes {
			counts[b.Class]++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pictures": list, "classes": counts})
}

// addTraining saves a training picture: a JPEG or PNG body, or JSON
// {"camera_id": 1} to take one from the camera now.
func (s *Server) addTraining(w http.ResponseWriter, r *http.Request) {
	p := store.TrainingPicture{By: who(r).Name}
	if ct := r.Header.Get("Content-Type"); strings.HasPrefix(ct, "image/") {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTrainingPicture))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "a training picture is at most 8 MB"})
			return
		}
		p.Picture = b
		if v := r.URL.Query().Get("camera"); v != "" {
			p.CameraID, _ = strconv.ParseInt(v, 10, 64)
		}
	} else {
		var req struct {
			CameraID int64 `json:"camera_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || req.CameraID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a picture, or {\"camera_id\": N} to take one"})
			return
		}
		cam, ok := s.cameraOr404(w, r, req.CameraID)
		if !ok {
			return
		}
		take := s.Snapshot
		if take == nil {
			take = ONVIFSnapshot
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		b, err := take(ctx, cam)
		if err != nil {
			s.Log.Info("training picture: snapshot failed", "camera", cam.ID, "err", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera did not send a picture"})
			return
		}
		// Kept and shown to whoever trains the model, so privacy zones
		// are covered as in live view.
		if covered, err := coverPrivacy(cam, b); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera sent a picture the server cannot read"})
			return
		} else if len(covered) > 0 {
			b = covered
		}
		p.Picture, p.CameraID = b, cam.ID
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(p.Picture))
	if err != nil || (format != "jpeg" && format != "png") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that is not a JPEG or PNG picture"})
		return
	}
	p.Width, p.Height = cfg.Width, cfg.Height
	if err := s.Store.AddTrainingPicture(r.Context(), &p); err != nil {
		s.internalError(w, "add training picture", err)
		return
	}
	s.audit(r, who(r).Name, "ai.training.add", strconv.FormatInt(p.ID, 10))
	writeJSON(w, http.StatusCreated, p)
}

// trainingID reads the training picture's {id} in the path. It answers 400
// and returns false when that is not a positive number.
func trainingID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid picture id"})
		return 0, false
	}
	return id, true
}

// trainingPicture sends one saved training picture.
func (s *Server) trainingPicture(w http.ResponseWriter, r *http.Request) {
	id, ok := trainingID(w, r)
	if !ok {
		return
	}
	p, err := s.Store.TrainingPicture(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "picture not found"})
		return
	}
	if err != nil {
		s.internalError(w, "training picture", err)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(p.Picture))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(p.Picture)
}

// setTrainingBoxes replaces a picture's boxes: {"boxes": [{"class":
// "forklift", "box": [x0, y0, x1, y1]}]}, as fractions of the picture.
func (s *Server) setTrainingBoxes(w http.ResponseWriter, r *http.Request) {
	id, ok := trainingID(w, r)
	if !ok {
		return
	}
	var req struct {
		Boxes []store.TrainingBox `json:"boxes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.Boxes) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 200 boxes in a picture"})
		return
	}
	for i := range req.Boxes {
		b := &req.Boxes[i]
		b.Class = strings.ToLower(strings.Join(strings.Fields(b.Class), " "))
		if !className.MatchString(b.Class) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a class name is 1 to 40 letters, digits, spaces, hyphens or apostrophes"})
			return
		}
		x0, y0, x1, y1 := b.Box[0], b.Box[1], b.Box[2], b.Box[3]
		if x0 < 0 || y0 < 0 || x1 > 1 || y1 > 1 || x1-x0 < 0.002 || y1-y0 < 0.002 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a box is x0, y0, x1, y1 between 0 and 1, with x1 > x0 and y1 > y0"})
			return
		}
	}
	err := s.Store.SetTrainingBoxes(r.Context(), id, req.Boxes)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "picture not found"})
		return
	}
	if err != nil {
		s.internalError(w, "set training boxes", err)
		return
	}
	p, _ := s.Store.TrainingPicture(r.Context(), id)
	p.Picture = nil
	writeJSON(w, http.StatusOK, p)
}

// deleteTraining removes a training picture and its boxes.
func (s *Server) deleteTraining(w http.ResponseWriter, r *http.Request) {
	id, ok := trainingID(w, r)
	if !ok {
		return
	}
	err := s.Store.DeleteTrainingPicture(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "picture not found"})
		return
	}
	if err != nil {
		s.internalError(w, "delete training picture", err)
		return
	}
	s.audit(r, who(r).Name, "ai.training.delete", strconv.FormatInt(id, 10))
	w.WriteHeader(http.StatusNoContent)
}

// trainingKit is the labelled pictures as a zip in the YOLO layout the
// training script reads: images/ and labels/ split into train and val,
// and classes.txt.
func (s *Server) trainingKit(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.TrainingPictures(r.Context(), true)
	if err != nil {
		s.internalError(w, "training kit", err)
		return
	}
	var classes []string
	for _, p := range list {
		for _, b := range p.Boxes {
			if !slices.Contains(classes, b.Class) {
				classes = append(classes, b.Class)
			}
		}
	}
	slices.Sort(classes)
	if len(classes) == 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "draw boxes around things in some pictures first"})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="amaxvms-training.zip"`)
	zw := zip.NewWriter(w)
	add := func(name string, b []byte) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	}
	// Oldest first, every fifth picture kept back to check the training.
	slices.Reverse(list)
	for i, p := range list {
		split := "train"
		if i%5 == 4 {
			split = "val"
		}
		ext := ".jpg"
		if http.DetectContentType(p.Picture) == "image/png" {
			ext = ".png"
		}
		var labels strings.Builder
		for _, b := range p.Boxes {
			// class x-centre y-centre width height, as fractions.
			fmt.Fprintf(&labels, "%d %.6f %.6f %.6f %.6f\n", slices.Index(classes, b.Class),
				(b.Box[0]+b.Box[2])/2, (b.Box[1]+b.Box[3])/2, b.Box[2]-b.Box[0], b.Box[3]-b.Box[1])
		}
		name := fmt.Sprintf("%06d", p.ID)
		if add("images/"+split+"/"+name+ext, p.Picture) != nil || add("labels/"+split+"/"+name+".txt", []byte(labels.String())) != nil {
			return
		}
	}
	add("classes.txt", []byte(strings.Join(classes, "\n")+"\n"))
	add("README.txt", []byte(kitReadme))
	zw.Close()
}

const kitReadme = `Amax VMS training kit

These are the pictures labelled in the app, in the YOLO layout:
images/train, images/val, labels/train, labels/val and classes.txt.

On a computer with an NVIDIA graphics card (8 GB or more), with Python 3.10
to 3.12 and the NVIDIA driver installed:

  python train_detector.py amaxvms-training.zip

train_detector.py is in the Amax VMS repository, packaging/models. It
fine-tunes the YOLOX-nano detector (Apache 2.0) on these pictures and
writes amaxvms-detector.zip. Install that in the app: Settings > System >
Site detector > Install.
`

// siteModelStatus says whether this site's own detector is installed and
// what it finds, or why object detection is off.
func (s *Server) siteModelStatus(w http.ResponseWriter, r *http.Request) {
	if s.Site == nil {
		writeJSON(w, http.StatusOK, detect.SiteStatus{Info: detect.SiteInfo{Classes: []string{}}, Error: "object detection is off on this server"})
		return
	}
	writeJSON(w, http.StatusOK, s.Site.Status())
}

// installSiteModel installs the training script's amaxvms-detector.zip.
func (s *Server) installSiteModel(w http.ResponseWriter, r *http.Request) {
	if s.Site == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "object detection is off on this server"})
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, detect.MaxSiteModel+(1<<20)))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "the model is too big"})
		return
	}
	if err := s.Site.Install(b); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the model could not be installed: " + err.Error()})
		return
	}
	st := s.Site.Status()
	s.audit(r, who(r).Name, "ai.detector.install", strings.Join(st.Info.Classes, ", "))
	writeJSON(w, http.StatusOK, st)
}

// removeSiteModel removes this site's own detector.
func (s *Server) removeSiteModel(w http.ResponseWriter, r *http.Request) {
	if s.Site == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.Site.Remove(); err != nil {
		s.internalError(w, "remove site model", err)
		return
	}
	s.audit(r, who(r).Name, "ai.detector.remove", "")
	w.WriteHeader(http.StatusNoContent)
}
