package media

import (
	"bufio"
	"strings"
	"testing"
)

func TestParseMounts(t *testing.T) {
	in := `/dev/sda2 / ext4 rw 0 0
proc /proc proc rw 0 0
tmpfs /run tmpfs rw 0 0
/dev/sdb1 /mnt/video\040disk xfs rw 0 0
/dev/sda2 /mnt/again ext4 rw 0 0
/dev/sdc1 /home ext4 rw 0 0
/dev/sdd1 /media/usb exfat rw 0 0
`
	got := parseMounts(bufio.NewScanner(strings.NewReader(in)))
	want := []string{"/", "/mnt/video disk", "/media/usb"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, v := range got {
		if v.Path != want[i] {
			t.Errorf("%d: %q, want %q", i, v.Path, want[i])
		}
	}
	if !got[0].System || got[0].Folder != "" {
		t.Errorf("root = %+v", got[0])
	}
}
