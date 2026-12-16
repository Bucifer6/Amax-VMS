// Part of the golden generator; see make-golden.sh. Not built with the server.
// Stubs and copies adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See ../../LICENSE.mediamtx.

// Package httpp is a cut-down copy of MediaMTX v1.22.1 protocols/httpp:
// the same handler chain (origin, server header, request filter, write
// timeout) and timeouts, plain HTTP only, no packet dumps.
package httpp

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/bluenviron/mediamtx/internal/logger"
)

const shutdownTimeout = 2 * time.Second

type Server struct {
	Address           string
	AllowOrigins      []string
	DumpPackets       bool
	DumpPacketsPrefix string
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	Encryption        bool
	ServerCert        string
	ServerKey         string
	Handler           http.Handler
	Parent            logger.Writer
	OnListenError     func(context.Context, error)

	ln    net.Listener
	inner *http.Server
	done  chan struct{}
}

func (s *Server) Initialize() error {
	h := s.Handler
	h = &handlerOrigin{h, s.AllowOrigins}
	h = &handlerServerHeader{h}
	h = &handlerFilterRequests{h}
	h = &handlerWriteTimeout{h, s.WriteTimeout}

	s.inner = &http.Server{
		Handler:     h,
		ReadTimeout: s.ReadTimeout,
		IdleTimeout: 30 * time.Second,
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	var err error
	s.ln, err = net.Listen("tcp", s.Address)
	if err != nil {
		return err
	}
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		s.inner.Serve(s.ln) //nolint:errcheck
	}()
	return nil
}

// Addr returns the listener address (added for the golden generator).
func (s *Server) Addr() string { return s.ln.Addr().String() }

func (s *Server) Close() {
	s.ln.Close()
	<-s.done
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	s.inner.Shutdown(ctx) //nolint:errcheck
	cancel()
}
