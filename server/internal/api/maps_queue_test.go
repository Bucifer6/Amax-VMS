package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A DXF upload read its whole body, up to 15 MB, and then waited up to a
// minute for the one drawing slot, so many uploads at once each held
// 15 MB for that minute (INPUT-2). Now only a few DXF uploads hold their
// body at once; the rest are refused with 503 as soon as the start of
// the file shows a DXF, before the rest of it is read.
func TestDXFUploadsAreRefusedBeforeTheirBodyWhenManyWait(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	res, body := doAs(t, ts, token, "POST", "/api/v1/maps", map[string]string{"name": "Ground floor"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	var m struct{ ID int64 }
	json.Unmarshal(body, &m)
	url := ts.URL + "/api/v1/maps/" + itoa(m.ID) + "/image"

	dxfSlot <- struct{}{} // another plan is being drawn
	held := true
	defer func() {
		if held {
			<-dxfSlot
		}
	}()
	// The start of a big DXF file; the rest of its 10 MB never comes.
	head := []byte("0\nSECTION\n2\nENTITIES\n" + strings.Repeat("999\nA comment line to fill the start of the file\n", 100))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const uploads = 8
	statuses := make(chan int, uploads)
	for range uploads {
		pr, pw := io.Pipe()
		defer pw.Close()
		go pw.Write(head)
		req, _ := http.NewRequestWithContext(ctx, "PUT", url, pr)
		req.ContentLength = 10 << 20
		req.Header.Set("Authorization", "Bearer "+token)
		go func() {
			res, err := ts.Client().Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			res.Body.Close()
			statuses <- res.StatusCode
		}()
	}
	// All but the few that may hold their body are refused, at once.
	refused := 0
	deadline := time.After(5 * time.Second)
	for refused < uploads-3 {
		select {
		case st := <-statuses:
			if st != http.StatusServiceUnavailable {
				t.Fatalf("an upload got %d while others wait, want 503", st)
			}
			refused++
		case <-deadline:
			t.Fatalf("%d of %d uploads refused within 5 s: the others wait holding their body", refused, uploads)
		}
	}

	// Once they end and the slot is free, an upload is drawn as before.
	cancel()
	<-dxfSlot
	held = false
	plan := strings.Join([]string{"0", "SECTION", "2", "ENTITIES", "0", "LINE", "10", "0", "20", "0", "11", "2000", "21", "1000", "0", "ENDSEC", "0", "EOF"}, "\n")
	for start := time.Now(); ; {
		req, _ := http.NewRequest("PUT", url, bytes.NewReader([]byte(plan)))
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			break
		}
		if res.StatusCode != http.StatusServiceUnavailable || time.Since(start) > 5*time.Second {
			t.Fatalf("upload after the others ended: %d", res.StatusCode)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
