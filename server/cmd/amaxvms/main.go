// Command amaxvms runs the Amax VMS server.
//
//	amaxvms serve     start the HTTPS API (default)
//	amaxvms discover  list ONVIF cameras on the local network and exit
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/api"
	"github.com/Bucifer6/amax-vms/server/internal/config"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/tlsutil"
)

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "discover":
		err = discover(args)
	default:
		err = fmt.Errorf("unknown command %q (use serve or discover)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "amaxvms:", err)
		os.Exit(1)
	}
}

func serve(args []string) error {
	cfg := config.Default()
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	fs.StringVar(&cfg.Listen, "listen", cfg.Listen, "HTTPS listen address")
	fs.StringVar(&cfg.DataDir, "data", cfg.DataDir, "data directory")
	fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	cert, created, err := tlsutil.EnsureCertificate(cfg.DataDir, tlsutil.LocalHosts())
	if err != nil {
		return err
	}
	if created {
		log.Info("created a self-signed TLS certificate", "dir", cfg.DataDir)
	}
	log.Info("TLS certificate", "sha256", tlsutil.Fingerprint(cert))

	token, created, err := config.EnsureAdminToken(cfg.DataDir)
	if err != nil {
		return err
	}
	if created {
		// Shown once so the installer can copy it; it stays in <data>/admin.token.
		fmt.Fprintf(os.Stderr, "\nAdmin API token (also saved in %s/admin.token):\n  %s\n\n", cfg.DataDir, token)
	}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           (&api.Server{AdminToken: token, Discover: onvif.Discover, Log: log}).Handler(),
		TLSConfig:         tlsutil.ServerConfig(cert),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()

	log.Info("Amax VMS server listening", "addr", "https://"+cfg.Listen)
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func discover(args []string) error {
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	timeout := fs.Duration("timeout", 3*time.Second, "how long to wait for answers")
	asJSON := fs.Bool("json", false, "print JSON")
	fs.Parse(args)

	devices, err := onvif.Discover(context.Background(), *timeout)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(devices)
	}
	if len(devices) == 0 {
		fmt.Println("No ONVIF devices answered. Check that the cameras are on this network and ONVIF is enabled.")
		return nil
	}
	for _, d := range devices {
		fmt.Printf("%-16s %-28s %s\n", d.Host(), d.Name, d.Hardware)
		fmt.Printf("%-16s profiles: %v\n", "", d.Profiles)
		for _, x := range d.XAddrs {
			fmt.Printf("%-16s %s\n", "", x)
		}
	}
	return nil
}
