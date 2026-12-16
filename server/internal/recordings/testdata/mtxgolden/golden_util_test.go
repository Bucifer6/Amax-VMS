// Part of the golden generator; see make-golden.sh. Not built with the server.
// Stubs and copies adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See ../../LICENSE.mediamtx.

package playback

import "net/url"

func urlQueryEscape(s string) string { return url.QueryEscape(s) }
