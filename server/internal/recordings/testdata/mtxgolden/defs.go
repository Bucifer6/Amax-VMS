// Part of the golden generator; see make-golden.sh. Not built with the server.
// Stubs and copies adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See ../../LICENSE.mediamtx.

package defs

// APIErrorStatus is the status of an error response.
type APIErrorStatus string

// statuses.
const (
	APIErrorStatusError APIErrorStatus = "error"
)

// APIError is a generic error (copied from MediaMTX v1.22.1 defs/api.go).
type APIError struct {
	Status APIErrorStatus `json:"status"`
	Error  string         `json:"error"`
}
