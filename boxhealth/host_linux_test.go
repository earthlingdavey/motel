package boxhealth

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestClockUnderASyscallFilter: under a filter that kills the process
// at adjtimex(2) and clock_adjtime(2), as an operator's
// SystemCallFilter=@system-service does, the real clock read returns.
// Each part runs in a child, which the filter is put on; the control
// shows the filter kills.
func TestClockUnderASyscallFilter(t *testing.T) {
	if part := os.Getenv("BOXHEALTH_FILTERED"); part != "" {
		filterClockCalls(t)
		switch part {
		case "control":
			var tx unix.Timex
			_, _ = unix.Adjtimex(&tx)
		case "clock":
			r := realHost("v0.0.0").clock(context.Background())
			t.Logf("the clock row under the filter: %s, %q", r.state, r.says)
		}
		return
	}
	for _, c := range []struct {
		part   string
		killed bool
	}{{"control", true}, {"clock", false}} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestClockUnderASyscallFilter$", "-test.v")
		cmd.Env = append(os.Environ(), "BOXHEALTH_FILTERED="+c.part)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		killed := errors.As(err, &exit) && exit.Sys().(syscall.WaitStatus).Signal() == syscall.SIGSYS
		if killed != c.killed || (!c.killed && err != nil) {
			t.Errorf("%s: %v, killed by the filter %t\n%s", c.part, err, killed, out)
			continue
		}
		t.Logf("%s: %v\n%s", c.part, err, out)
	}
}

// filterClockCalls puts on every thread of the process a seccomp filter
// that kills it at adjtimex(2) or clock_adjtime(2), as systemd does at
// a call outside a unit's SystemCallFilter=.
func filterClockCalls(t *testing.T) {
	runtime.LockOSThread()
	// The control's death would otherwise leave a core file in the tree.
	if err := unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}); err != nil {
		t.Fatal(err)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	prog := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // seccomp_data.nr
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 2, K: unix.SYS_ADJTIMEX},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 1, K: unix.SYS_CLOCK_ADJTIME},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	if _, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog))); e != 0 {
		t.Fatal(e)
	}
}
