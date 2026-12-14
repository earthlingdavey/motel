package boxhealth

import (
	"io/fs"
	"time"

	"golang.org/x/sys/unix"
)

func changeTime(name string) (time.Time, error) {
	var st unix.Stat_t
	if err := unix.Stat(name, &st); err != nil {
		return time.Time{}, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return time.Unix(st.Ctim.Unix()), nil
}
