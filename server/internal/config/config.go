// Package config holds the server's settings and first-run secrets.
package config

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Config is the server's runtime configuration.
type Config struct {
	// Listen is the HTTPS address, for example ":7443".
	Listen string
	// DataDir holds the certificate, secrets, database and recordings.
	DataDir string
}

// Default returns the default configuration.
func Default() Config {
	return Config{Listen: ":7443", DataDir: "data"}
}

// SetupCodeFile, in the data directory, holds the code an app on another
// computer needs to run the first-run setup. It exists only until the
// first account is made.
const SetupCodeFile = "setup.code"

// codeLetters leaves out letters and digits that look alike (0 O 1 I L).
const codeLetters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// EnsureSetupCode returns the first-run setup code, creating one when
// there is none. The second result is true when it was just created.
func EnsureSetupCode(dataDir string) (string, bool, error) {
	if c := ReadSetupCode(dataDir); c != "" {
		return c, false, nil
	}
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false, err
	}
	var b strings.Builder
	for i, x := range raw {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		// 256 % 31 leaves a slight bias; the code only needs to be unguessable
		// within the login limiter's 5 tries per 15 minutes.
		b.WriteByte(codeLetters[int(x)%len(codeLetters)])
	}
	code := b.String()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", false, err
	}
	if err := os.WriteFile(filepath.Join(dataDir, SetupCodeFile), []byte(code+"\n"), 0o600); err != nil {
		return "", false, err
	}
	return code, true, nil
}

// ReadSetupCode returns the setup code, or "" when setup is done.
func ReadSetupCode(dataDir string) string {
	b, err := os.ReadFile(filepath.Join(dataDir, SetupCodeFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// RemoveSetupCode deletes the setup code once setup is done.
func RemoveSetupCode(dataDir string) error {
	if err := os.Remove(filepath.Join(dataDir, SetupCodeFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RemoveOldAdminToken deletes the bootstrap admin token that versions
// before 0.15 made. It reports whether there was one.
func RemoveOldAdminToken(dataDir string) (bool, error) {
	err := os.Remove(filepath.Join(dataDir, "admin.token"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
