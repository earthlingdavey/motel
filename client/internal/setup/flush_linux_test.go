package setup

import (
	"bufio"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// What was typed before the question is dropped; what is typed after
// it is read.
func TestFlushInput(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("NOT RUN: no /dev/ptmx (" + err.Error() + ")")
	}
	defer func() { _ = master.Close() }()
	var unlock int32
	var n uint32
	for _, c := range []struct {
		req uintptr
		arg unsafe.Pointer
	}{{syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)}, {syscall.TIOCGPTN, unsafe.Pointer(&n)}} {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), c.req, uintptr(c.arg)); e != 0 {
			t.Fatal(e)
		}
	}
	pts, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pts.Close() }()
	if _, err := master.WriteString("typed ahead\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	flushInput(pts)
	if _, err := master.WriteString("answer\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(pts).ReadString('\n')
	if err != nil || line != "answer\n" {
		t.Errorf("read %q, %v; want the answer alone", line, err)
	}
}
