//go:build !linux && !darwin && !windows

package main

import (
	"errors"
	"path/filepath"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

var errNoService = errors.New("installing as a service is supported on Linux (systemd), macOS and Windows; start amaxvms serve with your init system instead")

func defaultServiceDataDir() string                         { return "/var/db/amaxvms" }
func serviceBinDir() string                                 { return "/usr/local/amaxvms" }
func runningAsService() bool                                { return false }
func runService([]string) error                             { return errNoService }
func logHint(dataDir string) string                         { return filepath.Join(dataDir, "amaxvms.log") }
func checkAdmin() error                                     { return errNoService }
func stopService() error                                    { return errNoService }
func installService(string, string, string, []string) error { return errNoService }
func removeService() error                                  { return errNoService }

type systemService struct{}

func elevate([]string) (bool, error)                        { return false, nil }
func (systemService) State() (svcState, error)              { return svcState{}, errNoService }
func (systemService) Control(string) error                  { return errNoService }
func (systemService) Definition() (string, []string, error) { return "", nil, errNoService }
func (systemService) Apply(string, string, string, []string) error {
	return errNoService
}
func (systemService) Logs(string, int) (string, error) { return "", errNoService }
func (systemService) Own(string) error                 { return nil }
func (systemService) GiveFolder(string) error          { return errNoService }
func (systemService) Account() media.ServiceAccount    { return media.ServiceAccount{} }

// grantFolderHint has nothing to add where the server is not a service.
func grantFolderHint(string) string { return "" }
