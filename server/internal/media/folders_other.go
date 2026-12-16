//go:build !unix && !windows

package media

import "path/filepath"

func osSystemFolders() []string { return nil }

func osHomeFolders() []string { return nil }

func isMountRoot(dir string) bool { return filepath.Dir(dir) == dir }

func MappedDrive(string) bool { return false }

// longPath is dir: only Windows has short names.
func longPath(dir string) string { return dir }
