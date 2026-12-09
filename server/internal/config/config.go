// Package config holds the server's settings and first-run secrets.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config is the server's runtime configuration.
type Config struct {
	// Listen is the HTTPS address, for example ":7443".
	Listen string
	// DataDir holds the certificate, secrets and, later, the database and recordings.
	DataDir string
}

// Default returns the default configuration.
func Default() Config {
	return Config{Listen: ":7443", DataDir: "data"}
}

// EnsureAdminToken returns the admin API token stored in the data directory,
// creating a random one on first run. The second result is true when a new
// token was created, so the caller can show it once.
//
// This bootstrap token protects the API until user accounts exist.
func EnsureAdminToken(dataDir string) (string, bool, error) {
	path := filepath.Join(dataDir, "admin.token")
	b, err := os.ReadFile(path)
	if err == nil {
		tok := strings.TrimSpace(string(b))
		if len(tok) < 32 {
			return "", false, fmt.Errorf("%s is too short; delete it to create a new token", path)
		}
		return tok, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false, err
	}
	tok := hex.EncodeToString(raw[:])
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", false, err
	}
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", false, err
	}
	return tok, true, nil
}
