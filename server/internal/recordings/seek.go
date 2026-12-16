// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/playback/segment_fmp4.go.
//
// Changes: tracksIdentical, used to join segments across a short gap; box
// order, trun sample counts and sample sizes and positions are checked, so
// a damaged file gives an error instead of a panic or a huge allocation,
// and with format=mp4 a sample past the end of the file is found before
// the clip's header is written.

package recordings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
)

const (
	sampleFlagIsNonSyncSample = 1 << 16
	concatenationTolerance    = 1 * time.Second

	// maxSampleSize bounds one sample's payload. Real video frames are far
	// smaller.
	maxSampleSize = 64 << 20

	// maxTrunSamples bounds the samples of one trun box, as mediacommon's
	// own part reader does (maxSamplesPerTrun). A part of Amax's recordings
	// lasts 1 second.
	maxTrunSamples = 120 * 160
)

var errTerminated = errors.New("terminated")

func durationGoToMp4(v time.Duration, timeScale uint32) int64 {
	timeScale64 := int64(timeScale)
	secs := v / time.Second
	dec := v % time.Second
	return int64(secs)*timeScale64 + int64(dec)*timeScale64/int64(time.Second)
}

func durationMp4ToGo(v int64, timeScale uint32) time.Duration {
	timeScale64 := int64(timeScale)
	secs := v / timeScale64
	dec := v % timeScale64
	return time.Duration(secs)*time.Second + time.Duration(dec)*time.Second/time.Duration(timeScale64)
}

func findMtxi(userData []amp4.IBox) *mtxi {
	for _, box := range userData {
		if i, ok := box.(*mtxi); ok {
			return i
		}
	}
	return nil
}

func segmentFMP4TracksAreEqual(tracks1 []*fmp4.InitTrack, tracks2 []*fmp4.InitTrack) bool {
	if len(tracks1) != len(tracks2) {
		return false
	}

	for i, track1 := range tracks1 {
		track2 := tracks2[i]

		if track1.ID != track2.ID ||
			track1.TimeScale != track2.TimeScale ||
			reflect.TypeOf(track1.Codec) != reflect.TypeOf(track2.Codec) {
			return false
		}
	}

	return true
}

// tracksIdentical is stricter than segmentFMP4TracksAreEqual: the codec
// parameters (for example SPS and PPS) must be the same too. Only then can
// a segment from another recorder run be joined to the clip's init.
func tracksIdentical(tracks1 []*fmp4.InitTrack, tracks2 []*fmp4.InitTrack) bool {
	if len(tracks1) != len(tracks2) {
		return false
	}

	for i, track1 := range tracks1 {
		track2 := tracks2[i]

		if track1.ID != track2.ID ||
			track1.TimeScale != track2.TimeScale ||
			!reflect.DeepEqual(track1.Codec, track2.Codec) {
			return false
		}
	}

	return true
}

func segmentFMP4CanBeConcatenated(
	prevInit *fmp4.Init,
	prevEnd time.Time,
	curInit *fmp4.Init,
	curStart time.Time,
) bool {
	mtxi1 := findMtxi(prevInit.UserData)
	mtxi2 := findMtxi(curInit.UserData)

	switch {
	case mtxi1 == nil && mtxi2 != nil:
		return false

	case mtxi1 != nil && mtxi2 == nil:
		return false

	case mtxi1 == nil && mtxi2 == nil: // legacy method
		return segmentFMP4TracksAreEqual(prevInit.Tracks, curInit.Tracks) &&
			!curStart.Before(prevEnd.Add(-concatenationTolerance)) &&
			!curStart.After(prevEnd.Add(concatenationTolerance))

	default:
		return bytes.Equal(mtxi1.StreamID[:], mtxi2.StreamID[:]) &&
			(mtxi1.SegmentNumber+1) == mtxi2.SegmentNumber
	}
}

func segmentFMP4MuxParts(
	ctx context.Context,
	r segmentFile,
	startDTS time.Duration,
	duration time.Duration,
	tracks []*fmp4.InitTrack,
	m muxer,
) (time.Duration, error) {
	var startDTSMP4 int64
	var durationMP4 int64
	moofOffset := uint64(0)
	var tfhd *amp4.Tfhd
	var tfdt *amp4.Tfdt
	var timeScale uint32
	var segmentDuration time.Duration
	breakAtNextMdat := false

	knownSize, err := r.fileSize(false)
	if err != nil {
		return 0, err
	}

	_, err = amp4.ReadBoxStructure(r, func(h *amp4.ReadHandle) (any, error) {
		switch h.BoxInfo.Type.String() {
		case "moof":
			// parts before the requested start (and, with format=mp4, all parts)
			// are read without writing anything to the client,
			// therefore a client disconnection must be detected here.
			if errCtx := ctx.Err(); errCtx != nil {
				return nil, errCtx
			}
			moofOffset = h.BoxInfo.Offset
			tfhd = nil
			tfdt = nil
			return h.Expand()

		case "traf":
			return h.Expand()

		case "tfhd":
			box, _, err := h.ReadPayload()
			if err != nil {
				return nil, err
			}
			tfhd = box.(*amp4.Tfhd)

		case "tfdt":
			if tfhd == nil {
				return nil, fmt.Errorf("tfdt box before tfhd")
			}

			box, _, err := h.ReadPayload()
			if err != nil {
				return nil, err
			}
			tfdt = box.(*amp4.Tfdt)

			track := findInitTrack(tracks, int(tfhd.TrackID))
			if track == nil {
				return nil, fmt.Errorf("invalid track ID: %v", tfhd.TrackID)
			}

			m.setTrack(int(tfhd.TrackID))
			timeScale = track.TimeScale
			startDTSMP4 = durationGoToMp4(startDTS, track.TimeScale)
			durationMP4 = durationGoToMp4(duration, track.TimeScale)

		case "trun":
			if tfdt == nil {
				return nil, fmt.Errorf("trun box before tfdt")
			}

			if err := checkTrunAt(r, h.BoxInfo); err != nil {
				return nil, err
			}

			box, _, err := h.ReadPayload()
			if err != nil {
				return nil, err
			}
			trun := box.(*amp4.Trun)

			dataOffset := moofOffset + uint64(trun.DataOffset)
			dts := int64(tfdt.BaseMediaDecodeTimeV1) + startDTSMP4

			for _, e := range trun.Entries {
				if dts >= durationMP4 {
					breakAtNextMdat = true
					break
				}

				sampleOffset := dataOffset
				sampleSize := e.SampleSize

				// with format=mp4, payloads are read only after the clip's
				// header is written. Check now that the sample is in the
				// file, so a damaged or cut segment ends the clip cleanly.
				if sampleSize > maxSampleSize {
					return nil, fmt.Errorf("sample too large: %d bytes", sampleSize)
				}
				if err = checkSampleInFile(r, &knownSize, sampleOffset, sampleSize); err != nil {
					return nil, err
				}

				err = m.writeSample(
					dts,
					e.SampleCompositionTimeOffsetV1,
					(e.SampleFlags&sampleFlagIsNonSyncSample) != 0,
					e.SampleSize,
					func() ([]byte, error) {
						// with format=mp4, payloads are read while the file is written.
						if errCtx := ctx.Err(); errCtx != nil {
							return nil, errCtx
						}
						payload := make([]byte, sampleSize)
						n, err2 := r.ReadAt(payload, int64(sampleOffset))
						if err2 != nil {
							return nil, err2
						}
						if n != int(sampleSize) {
							return nil, fmt.Errorf("partial read")
						}

						return payload, nil
					},
				)
				if err != nil {
					return nil, err
				}

				dataOffset += uint64(e.SampleSize)
				dts += int64(e.SampleDuration)
			}

			m.writeFinalDTS(dts)

			segmentElapsed := durationMp4ToGo(dts-startDTSMP4, timeScale)

			if segmentElapsed > segmentDuration {
				segmentDuration = segmentElapsed
			}

		case "mdat":
			if breakAtNextMdat {
				return nil, errTerminated
			}
		}
		return nil, nil
	})
	if err != nil && !errors.Is(err, errTerminated) {
		return 0, err
	}

	return segmentDuration, nil
}

// segmentFile is an open segment, as segmentFMP4MuxParts reads it.
type segmentFile interface {
	io.Reader
	io.Seeker
	io.ReaderAt

	// fileSize is the size of the file when it was opened or last
	// measured; with refresh, it is measured again.
	fileSize(refresh bool) (int64, error)
}

// checkSampleInFile fails when a sample lies past the end of the file.
// *size is the last known size. It is measured again before failing,
// because a segment that is still being written grows.
func checkSampleInFile(r segmentFile, size *int64, offset uint64, n uint32) error {
	inside := func(size int64) bool {
		return size >= 0 && offset <= uint64(size) && uint64(n) <= uint64(size)-offset
	}
	if inside(*size) {
		return nil
	}

	s, err := r.fileSize(true)
	if err != nil {
		return err
	}
	*size = s
	if !inside(s) {
		return fmt.Errorf("sample past the end of the file: %d bytes at %d, file size %d", n, offset, s)
	}
	return nil
}

// Flags of the optional fields of a trun box.
const (
	trunDataOffsetPresent       = 0x000001
	trunFirstSampleFlagsPresent = 0x000004
	trunSampleDurationPresent   = 0x000100
	trunSampleSizePresent       = 0x000200
	trunSampleFlagsPresent      = 0x000400
	trunSampleCTOPresent        = 0x000800
)

// checkTrun checks the sample count of a trun box against its payload
// size, before go-mp4 parses it. head is the first 8 bytes of the payload
// (version, flags and sample count). go-mp4 adds one entry for each
// counted sample. When the flags carry no field per sample, an entry takes
// no bytes, so a damaged count would make it add up to 2^32 entries.
// MediaMTX always writes the duration and size of each sample. Parsing is
// slow (go-mp4 uses reflection), so the count is bounded too.
func checkTrun(head []byte, payloadSize uint64) error {
	if len(head) < 8 || payloadSize < 8 {
		return fmt.Errorf("invalid trun box size: %d", payloadSize)
	}
	if payloadSize > maxBoxSize {
		return fmt.Errorf("invalid trun box size: %d", payloadSize)
	}

	flags := uint32(head[1])<<16 | uint32(head[2])<<8 | uint32(head[3])
	count := uint64(boxSize(head[4:8]))

	fixed := uint64(8)
	for _, f := range []uint32{trunDataOffsetPresent, trunFirstSampleFlagsPresent} {
		if flags&f != 0 {
			fixed += 4
		}
	}
	entrySize := uint64(0)
	for _, f := range []uint32{trunSampleDurationPresent, trunSampleSizePresent, trunSampleFlagsPresent, trunSampleCTOPresent} {
		if flags&f != 0 {
			entrySize += 4
		}
	}

	if fixed > payloadSize {
		return fmt.Errorf("invalid trun box size: %d", payloadSize)
	}
	if count > maxTrunSamples {
		return fmt.Errorf("invalid trun box: %d samples, at most %d", count, maxTrunSamples)
	}
	if count > 0 && (entrySize == 0 || count*entrySize > payloadSize-fixed) {
		return fmt.Errorf("invalid trun box: %d samples of %d bytes in %d bytes", count, entrySize, payloadSize-fixed)
	}
	return nil
}

// checkTrunAt runs checkTrun on the trun box described by bi.
func checkTrunAt(r io.ReaderAt, bi amp4.BoxInfo) error {
	if bi.Size < bi.HeaderSize {
		return fmt.Errorf("invalid trun box size: %d", bi.Size)
	}
	payloadSize := bi.Size - bi.HeaderSize
	if payloadSize < 8 || payloadSize > maxBoxSize {
		return fmt.Errorf("invalid trun box size: %d", payloadSize)
	}

	head := make([]byte, 8)
	n, err := r.ReadAt(head, int64(bi.Offset+bi.HeaderSize))
	if n < len(head) {
		if err == nil || errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	return checkTrun(head, payloadSize)
}
