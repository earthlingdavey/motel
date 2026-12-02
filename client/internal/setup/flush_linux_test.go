package setup

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// openPty is a terminal's two ends: what is written to master is what
// a person types on pts.
func openPty(t *testing.T) (master, pts *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("NOT RUN: no /dev/ptmx (" + err.Error() + ")")
	}
	t.Cleanup(func() { _ = master.Close() })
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
	pts, err = os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pts.Close() })
	return master, pts
}

// What was typed before the question is dropped; what is typed after
// it is read.
func TestFlushInput(t *testing.T) {
	master, pts := openPty(t)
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

// confirm drops an Enter typed before its question.
func TestConfirmDropsTypedAhead(t *testing.T) {
	master, pts := openPty(t)
	if _, err := master.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	go func() {
		time.Sleep(200 * time.Millisecond)
		_, _ = master.WriteString("n\n")
	}()
	s := &Setup{Stdin: pts, Stdout: io.Discard, host: "box"}
	s.in = bufio.NewReader(pts)
	run, err := s.confirm(context.Background(), "init", 1)
	var stopped *Stopped
	if run || !errors.As(err, &stopped) {
		t.Errorf("run %v, err %v: the Enter typed ahead answered", run, err)
	}
}
