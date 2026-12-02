//go:build linux || darwin

package setup

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// flushInput drops what was typed on the terminal r is before the
// question now asked: an Enter pressed while apt ran answers nothing.
func flushInput(r io.Reader) {
	f, ok := r.(*os.File)
	if !ok {
		return
	}
	t, err := unix.IoctlGetTermios(int(f.Fd()), getTermios)
	if err != nil {
		return
	}
	_ = unix.IoctlSetTermios(int(f.Fd()), setTermiosFlush, t)
}
