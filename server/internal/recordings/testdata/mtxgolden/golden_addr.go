// Part of the golden generator; see make-golden.sh. Not built with the server.
// Stubs and copies adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See ../../LICENSE.mediamtx.

package playback

// Addr returns the address the server listens on (added for the golden generator).
func (s *Server) Addr() string { return s.httpServer.Addr() }
