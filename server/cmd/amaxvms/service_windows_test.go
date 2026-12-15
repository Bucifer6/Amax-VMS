package main

import (
	"reflect"
	"testing"
)

// The service runs as its own virtual account, not LocalSystem, so its
// folders must name that account; nobody else but the system and
// administrators may read them, and an account an administrator chose
// for the service.
func TestFolderGrantsGiveTheServiceAccount(t *testing.T) {
	got := folderGrants(`D:\Amax VMS Recordings`, serviceAccount, "")
	want := []string{`D:\Amax VMS Recordings`, "/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
		"/grant:r", `NT SERVICE\amaxvms:(OI)(CI)M`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folderGrants =\n%q\nwant\n%q", got, want)
	}
	got = folderGrants(`D:\Amax VMS Recordings`, serviceAccount, `CORP\svc-vms`)
	want = append(want, "/grant:r", `CORP\svc-vms:(OI)(CI)F`)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folderGrants for a chosen account =\n%q\nwant\n%q", got, want)
	}
}
