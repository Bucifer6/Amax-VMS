package accessctl

import (
	"os"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
)

// TestMain lets the package's outbound clients call the test servers,
// which listen on this computer.
func TestMain(m *testing.M) {
	outbound.AllowLoopback = true
	os.Exit(m.Run())
}
