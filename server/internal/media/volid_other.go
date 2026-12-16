//go:build !linux && !darwin && !windows

package media

import (
	"fmt"
	"os"
	"syscall"
)

func volumeInfo(dir string) (VolumeInfo, error) {
	var v VolumeInfo
	fi, err := os.Stat(dir)
	if err != nil {
		return v, err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		v.IDs = append(v.IDs, fmt.Sprintf("dev:%d", st.Dev))
	}
	return v, nil
}
