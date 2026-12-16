// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/recordstore/mp4_boxes.go.

package recordings

import (
	amp4 "github.com/abema/go-mp4"
)

func boxTypeMtxi() amp4.BoxType { return amp4.StrToBoxType("mtxi") }

// Only version 0 is registered. A segment whose mtxi box has another
// version fails to parse with amp4.ErrUnsupportedBoxVersion and is skipped
// with the reason "version".
func init() { //nolint:gochecknoinits
	amp4.AddBoxDef(&mtxi{}, 0)
}

// mtxi is the segment information MediaMTX writes in the user data of each
// segment: which recorder run wrote it, its number in that run and the DTS
// of its first sample.
type mtxi struct {
	amp4.FullBox  `mp4:"0,extend"`
	StreamID      [16]byte `mp4:"1,size=8"`
	SegmentNumber uint64   `mp4:"2,size=64"`
	DTS           int64    `mp4:"3,size=64"`
	NTP           int64    `mp4:"4,size=64"`
}

// GetType implements amp4.IBox.
func (*mtxi) GetType() amp4.BoxType {
	return boxTypeMtxi()
}
