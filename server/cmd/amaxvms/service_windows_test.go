package main

import (
	"reflect"
	"testing"
)

// The service runs as its own virtual account, not LocalSystem, so its
// folders must name that account; nobody else but the system and
// administrators may read them.
func TestFolderGrantsGiveTheServiceAccount(t *testing.T) {
	got := folderGrants(`D:\Amax VMS Recordings`)
	want := []string{`D:\Amax VMS Recordings`, "/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
		"/grant:r", `NT SERVICE\amaxvms:(OI)(CI)M`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folderGrants =\n%q\nwant\n%q", got, want)
	}
}
