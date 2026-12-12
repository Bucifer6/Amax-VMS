// Command loadtest opens many live streams on an Amax VMS server at once,
// over WebRTC (WHEP) as the apps do, and reports what got through. It is
// for measuring how many viewers a server can serve; not shipped.
//
//	go run . -server https://127.0.0.1 -user admin -token <session token> \
//	    -paths cam1_lo,cam2_lo -viewers 50 -for 30s
//
// Each viewer picks the next path in turn. The server's certificate is
// not checked (test servers use their own).
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

type result struct {
	path    string
	status  int // WHEP answer, 201 when admitted
	bytes   atomic.Int64
	packets atomic.Int64
	first   atomic.Int64 // ms to the first packet
}

func main() {
	server := flag.String("server", "https://127.0.0.1", "server address, without port")
	port := flag.Int("port", 8889, "WebRTC port")
	user := flag.String("user", "admin", "user name")
	token := flag.String("token", "", "session token")
	paths := flag.String("paths", "cam1_lo", "comma-separated stream paths, used in turn")
	viewers := flag.Int("viewers", 10, "how many streams to open")
	dur := flag.Duration("for", 20*time.Second, "how long to watch")
	ramp := flag.Duration("ramp", 20*time.Millisecond, "pause between opening streams")
	flag.Parse()

	hc := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(*user+":"+*token))
	list := strings.Split(*paths, ",")
	ctx, cancel := context.WithTimeout(context.Background(), *dur+time.Duration(*viewers)**ramp+20*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	results := make([]*result, *viewers)
	start := time.Now()
	for i := range *viewers {
		r := &result{path: list[i%len(list)]}
		results[i] = r
		wg.Add(1)
		go func() {
			defer wg.Done()
			watch(ctx, hc, fmt.Sprintf("%s:%d/%s/whep", *server, *port, r.path), auth, *dur, r)
		}()
		time.Sleep(*ramp)
	}
	wg.Wait()
	elapsed := time.Since(start)

	byStatus := map[int]int{}
	var total, ok int64
	var firsts []int64
	for _, r := range results {
		byStatus[r.status]++
		total += r.bytes.Load()
		if r.packets.Load() > 0 {
			ok++
			firsts = append(firsts, r.first.Load())
		}
	}
	sort.Slice(firsts, func(i, j int) bool { return firsts[i] < firsts[j] })
	pct := func(p float64) int64 {
		if len(firsts) == 0 {
			return 0
		}
		return firsts[int(p*float64(len(firsts)-1))]
	}
	fmt.Printf("viewers %d, answers %v, receiving video %d\n", *viewers, byStatus, ok)
	fmt.Printf("received %.1f Mbps in all (%.2f Mbps each) over %s\n", float64(total)*8/dur.Seconds()/1e6, float64(total)*8/dur.Seconds()/1e6/float64(max(ok, 1)), elapsed.Round(time.Second))
	fmt.Printf("first video after: median %d ms, 95%% %d ms\n", pct(0.5), pct(0.95))
}

func watch(ctx context.Context, hc *http.Client, url, auth string, dur time.Duration, r *result) {
	var se webrtc.SettingEngine
	se.SetIncludeLoopbackCandidate(true)
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		log.Print(err)
		return
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		log.Print(err)
		return
	}
	began := time.Now()
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		buf := make([]byte, 1600)
		for {
			n, _, err := t.Read(buf)
			if err != nil {
				return
			}
			if r.packets.Add(1) == 1 {
				r.first.Store(time.Since(began).Milliseconds())
			}
			r.bytes.Add(int64(n))
		}
	})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		return
	}
	<-gathered
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBufferString(pc.LocalDescription().SDP))
	req.Header.Set("Content-Type", "application/sdp")
	req.Header.Set("Authorization", auth)
	res, err := hc.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "whep:", err)
		return
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	r.status = res.StatusCode
	if res.StatusCode != http.StatusCreated {
		return
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: string(body)}); err != nil {
		return
	}
	select {
	case <-time.After(dur):
	case <-ctx.Done():
	}
	if loc := res.Header.Get("Location"); loc != "" {
		del, _ := http.NewRequest(http.MethodDelete, res.Request.URL.ResolveReference(mustURL(loc)).String(), nil)
		del.Header.Set("Authorization", auth)
		if res, err := hc.Do(del); err == nil {
			res.Body.Close()
		}
	}
}
