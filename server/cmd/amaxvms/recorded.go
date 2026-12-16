package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// playbackPort is the port recorded video is served on; 0 is the media
// settings' default, 9996. Only tests change it.
var playbackPort int

// newRecordedVideo builds the server's recorded-video service, which
// serves and exports the recordings on the recording disks whether or
// not MediaMTX is installed (build step 3c of
// docs/product/recording-disks-design.md). The disks find each stream's
// recordings, and say which disks that may hold some can't be read now
// (media.Disks.Lookup). They know the cameras of the store now and
// every 20 seconds after; the API tells them of each change at once
// (api.Server.CamerasChanged).
//
// A recording it can't open or read is noted by the disks
// (media.Disks.NoteSkipped), so System health lists it and the
// unreadable check of its disk tries it again, whether or not MediaMTX
// runs (build step 5).
func newRecordedVideo(ctx context.Context, db *store.Store, disks *media.Disks, authorize recordings.Authorizer, log *slog.Logger) (*recordings.Server, error) {
	cams, err := db.Cameras(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the cameras for recorded video: %w", err)
	}
	disks.SetCameras(cams)
	go disks.Follow(ctx, 20*time.Second, db.Cameras)
	rs, err := recordings.New(recordings.Config{
		Folders:   disks.Lookup,
		Authorize: authorize,
		Log:       log,
		OnSkipped: disks.NoteSkipped,
	})
	if err != nil {
		return nil, err
	}
	return rs, nil
}

// relayPorts are the local addresses remote access reaches through the
// relay, besides the API: recorded video always, as the server serves it
// itself, and live video (WebRTC, HLS) only when MediaMTX is installed.
func relayPorts(set media.Settings, live bool) map[string]string {
	ports := map[string]string{"playback": fmt.Sprintf("127.0.0.1:%d", set.PlaybackPort)}
	if live {
		ports["webrtc"] = fmt.Sprintf("127.0.0.1:%d", set.WebRTCPort)
		ports["hls"] = fmt.Sprintf("127.0.0.1:%d", set.HLSPort)
	}
	return ports
}

// recordedRetry is how long serveRecordedVideo first waits before it
// tries again; the wait doubles up to recordedRetryMax.
var recordedRetry, recordedRetryMax = 5 * time.Second, time.Minute

// serveRecordedVideo serves recorded video until ctx ends. serve is the
// recorded-video server's ListenAndServe on the playback port (addr). It
// waits by itself while another program has the port, and returns on
// any other failure: on Windows, for example, a port in a range the
// system keeps for itself, or one another program holds for its own use
// alone, is refused with "access denied". Such a failure can pass, so
// serve is tried again, after a wait that doubles from 5 seconds to a
// minute, as MediaMTX was started again when its own playback server
// could not listen. A failure is logged at most once a minute, and System
// health shows it while it lasts (recordings.Server.Listening).
func serveRecordedVideo(ctx context.Context, serve func(context.Context) error, addr string, log *slog.Logger) {
	wait := recordedRetry
	var logged time.Time
	for {
		began := time.Now()
		err := serve(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the recorded video server stopped")
		}
		if time.Since(began) >= recordedRetryMax {
			// It served, or waited for the port, for a while: this is a
			// new failure.
			wait = recordedRetry
		}
		if logged.IsZero() || time.Since(logged) >= time.Minute {
			log.Error("recorded video can't be served, so recordings can't be played (export still works); trying again",
				"addr", addr, "err", err, "in", wait)
			logged = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, recordedRetryMax)
	}
}
