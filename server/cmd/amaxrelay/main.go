// Command amaxrelay is the relay that lets Amax VMS apps reach servers from
// outside their sites. Servers connect out to it; it never sees inside the
// end-to-end encrypted connections it joins. Run it on a small cloud server
// with a public address:
//
//	amaxrelay -domain relay.example.com -join-key-file /etc/amaxrelay/key
//
// Servers either bring the join key or ask to join: the owner approves them
// on the admin page at https://relay.example.com/admin (opened with the
// join key, or -admin-key-file), or makes a one-time enrolment code there
// for the installer to type on the server. Approved servers are kept in
// sites.json in the -data folder.
//
// It also answers STUN on UDP port 3478, so apps can often get video from
// a server directly instead of through the relay.
//
// It gets a certificate for the domain from Let's Encrypt by itself (port
// 443 must be reachable), or uses -cert and -key.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/Bucifer6/amax-vms/server/internal/relay"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "new-key" {
		b := make([]byte, 24)
		rand.Read(b)
		fmt.Println(hex.EncodeToString(b))
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "amaxrelay:", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", ":443", "HTTPS listen address")
	domain := flag.String("domain", "", "the relay's domain name, for a Let's Encrypt certificate")
	email := flag.String("email", "", "contact address for Let's Encrypt (optional)")
	data := flag.String("data", "amaxrelay-data", "folder for the certificate cache")
	certFile := flag.String("cert", "", "certificate file, instead of Let's Encrypt")
	keyFile := flag.String("key", "", "key file for -cert")
	joinKeyFile := flag.String("join-key-file", "", "file holding the key servers need to use this relay (make one with: amaxrelay new-key)")
	stun := flag.String("stun", ":3478", "UDP address for STUN, which helps apps reach servers peer to peer; empty turns it off")
	open := flag.Bool("open", false, "let any server use the relay without a join key")
	adminKeyFile := flag.String("admin-key-file", "", "file holding the key for the admin page at /admin, where you approve servers and make enrolment codes; default: the join key")
	noAdmin := flag.Bool("no-admin", false, "turn the admin page off (servers then need the join key)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	key := strings.TrimSpace(os.Getenv("AMAXRELAY_JOIN_KEY"))
	if *joinKeyFile != "" {
		b, err := os.ReadFile(*joinKeyFile)
		if err != nil {
			return err
		}
		key = strings.TrimSpace(string(b))
	}
	if key == "" && !*open {
		return errors.New("set a join key with -join-key-file (or AMAXRELAY_JOIN_KEY), or pass -open")
	}

	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Servers present their own certificate, which names their site.
		ClientAuth: tls.RequestClientCert,
		NextProtos: []string{"http/1.1"},
	}
	switch {
	case *certFile != "":
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			return err
		}
		cfg.Certificates = []tls.Certificate{cert}
	case *domain != "":
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(*domain),
			Cache:      autocert.DirCache(filepath.Join(*data, "certs")),
			Email:      *email,
		}
		cfg.GetCertificate = m.GetCertificate
		cfg.NextProtos = append(cfg.NextProtos, "acme-tls/1")
	default:
		return errors.New("pass -domain for a Let's Encrypt certificate, or -cert and -key")
	}

	adminKey := key
	if *adminKeyFile != "" {
		b, err := os.ReadFile(*adminKeyFile)
		if err != nil {
			return err
		}
		adminKey = strings.TrimSpace(string(b))
	}
	if *noAdmin {
		adminKey = ""
	}
	if adminKey != "" && len(adminKey) < 16 {
		return errors.New("the admin key must be at least 16 characters (make one with: amaxrelay new-key)")
	}
	sites, err := relay.LoadSites(filepath.Join(*data, "sites.json"))
	if err != nil {
		return fmt.Errorf("read the approved servers: %w", err)
	}
	rel := &relay.Relay{JoinKey: key, Sites: sites, AdminKey: adminKey, Log: log}
	// The relay's requests have no body and are taken over (or answered)
	// within seconds, so a request may take 30 seconds in all; taken-over
	// connections clear the deadline. Idle connections close after 2
	// minutes.
	srv := &http.Server{
		Addr:              *listen,
		Handler:           rel.Handler(),
		TLSConfig:         cfg,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if *stun != "" {
		pc, err := net.ListenPacket("udp", *stun)
		if err != nil {
			return err
		}
		go relay.STUN(ctx, pc)
	}
	log.Info("amaxrelay listening", "addr", *listen, "domain", *domain, "admin_page", adminKey != "")
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
