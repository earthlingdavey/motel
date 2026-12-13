package local

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestIsHostname(t *testing.T) {
	for _, h := range []string{"deploy.example.com", "a", "127.0.0.1", "x-1.example"} {
		if !IsHostname(h) {
			t.Errorf("%q refused", h)
		}
	}
	for _, h := range []string{"", "Deploy.example.com", "deploy.EXAMPLE.com", "deploy_example.com", "-a.example", "a-.example", "a..example", "a.example.", strings.Repeat("a", 64) + ".example", "deploy.example.com:443", "déploy.example"} {
		if IsHostname(h) {
			t.Errorf("%q taken", h)
		}
	}
}

// git that answers rev-parse with top.
type gitTop string

func (g gitTop) Output(_ context.Context, c Cmd) ([]byte, error) {
	if c.Name == "git" && c.Args[0] == "rev-parse" {
		return []byte(string(g) + "\n"), nil
	}
	return nil, errors.New("exit status 1")
}

// A directory named without a dot is the repository's own, never a
// box, whatever it holds.
func TestBoxRepoNeedsADot(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"docs", "packaging", "deploy.example.com"} {
		if err := os.MkdirAll(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, d, "Caddyfile"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo, ok := BoxRepo(context.Background(), gitTop(top), filepath.Join(top, "docs"))
	if !ok || !slices.Equal(repo.Boxes, []string{"deploy.example.com"}) || repo.Here != "" {
		t.Fatalf("BoxRepo = %+v, %v; want the one dotted box, and docs not a box", repo, ok)
	}
	if err := os.RemoveAll(filepath.Join(top, "deploy.example.com")); err != nil {
		t.Fatal(err)
	}
	if repo, ok := BoxRepo(context.Background(), gitTop(top), top); ok {
		t.Fatalf("a repository whose only Caddyfiles are in docs/ and packaging/ is a box repository: %+v", repo)
	}
}

// asked records every program run through it, answering rev-parse with
// top.
type asked struct {
	top  string
	runs []string
}

func (a *asked) Output(_ context.Context, c Cmd) ([]byte, error) {
	a.runs = append(a.runs, c.Name+" "+strings.Join(c.Args, " "))
	if c.Name == "git" && c.Args[0] == "rev-parse" {
		return []byte(a.top + "\n"), nil
	}
	return nil, errors.New("exit status 1")
}

// BoxRepo asks git for the top level alone and reads the boxes from
// the directory: what git lists runs programs a repository's config
// names (the accepted row on what a box is, in the README's "Accepted,
// for `signer add`").
func TestBoxRepoAsksGitOnlyTheTop(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(top, "deploy.example.com"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "deploy.example.com", "Caddyfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	run := &asked{top: top}
	if _, ok := BoxRepo(context.Background(), run, top); !ok {
		t.Fatal("no box repository")
	}
	if want := []string{"git rev-parse --show-toplevel"}; !slices.Equal(run.runs, want) {
		t.Fatalf("BoxRepo ran %q, want %q alone", run.runs, want)
	}
}

// A program that leaves a child holding its stdout cannot hang the
// client past waitDelay.
func TestExecDoesNotWaitForAChildLeftBehind(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("SKIPPED — NOT TESTED HERE: no sh to start a program that leaves a child behind")
	}
	start := time.Now()
	out, err := Exec{}.Output(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "sleep 5 & echo done"}})
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("Output took %s: it waited for the child", took)
	}
	if string(out) != "done\n" || (err != nil && !errors.Is(err, exec.ErrWaitDelay)) {
		t.Fatalf("out %q, err %v", out, err)
	}
}

// FD3 reaches the program as its descriptor 3.
func TestExecFD3(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("SKIPPED — NOT TESTED HERE: no sh")
	}
	out, err := Exec{}.Output(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "cat <&3; cat"}, Stdin: []byte("in\n"), FD3: []byte("three\n")})
	if err != nil || string(out) != "three\nin\n" {
		t.Fatalf("out %q, err %v", out, err)
	}
}

// A box is a regular Caddyfile in a dotted directory, and the shell's
// directory names it only from inside that directory.
func TestBoxRepoHere(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a.example.com/apps", "dir.example.com/Caddyfile"} {
		if err := os.MkdirAll(filepath.Join(top, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(top, "a.example.com", "Caddyfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for dir, here := range map[string]string{
		filepath.Join(top, "a.example.com", "apps"): "a.example.com",
		filepath.Join(top, "a.example.com"):         "a.example.com",
		top:                                         "",
		filepath.Join(top, "dir.example.com"):       "",
		outside:                                     "",
	} {
		repo, ok := BoxRepo(context.Background(), gitTop(top), dir)
		if !ok || !slices.Equal(repo.Boxes, []string{"a.example.com"}) || repo.Here != here {
			t.Errorf("from %s: %+v, %v; want the one box, here %q (a Caddyfile that is a directory is no box)", dir, repo, ok, here)
		}
	}
}

// TestNoTerminal: a program run with NoTerminal leads a session of its
// own, which has no controlling terminal, and finds OpenSSH told to ask
// only a program that fails (SSH_ASKPASS_REQUIRE=force).
func TestNoTerminal(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("NOT RUN: no /proc to read a session from")
	}
	out, err := Exec{}.Output(context.Background(), Cmd{Name: "sh", NoTerminal: true,
		Args: []string{"-c", `printf '%s|%s|' "$SSH_ASKPASS_REQUIRE" "$SSH_ASKPASS"; read -r line < /proc/$$/stat; echo "$line"`}})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(string(out), "|", 3)
	if len(parts) != 3 || parts[0] != "force" || filepath.Base(parts[1]) != "false" {
		t.Fatalf("the program sees %q", out)
	}
	// /proc/<pid>/stat: pid (comm) state ppid pgrp session …
	f := strings.Fields(parts[2][strings.LastIndexByte(parts[2], ')')+1:])
	pid := strings.Fields(parts[2])[0]
	if len(f) < 4 || f[3] != pid {
		t.Errorf("the program is not the leader of its own session: pid %s, session %v", pid, f)
	}
}

// TestNoTerminalEndsWhatTheProgramStarted: when the context of a
// program run with NoTerminal ends, what it started ends with it, not
// the program alone: ssh-keygen's ssh-sk-helper would otherwise go on
// holding a hardware key's request for a touch after the TUI gave the
// signature up. The child holds a FIFO open, which reads its end of
// file once the child is gone.
func TestNoTerminalEndsWhatTheProgramStarted(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("SKIPPED — NOT TESTED HERE: no sh to start a program that starts a child")
	}
	dir := t.TempDir()
	fifo, pidFile := filepath.Join(dir, "held"), filepath.Join(dir, "pid")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// Left running only by a failure of this test; after a pass the pid
	// may be another process's.
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ran := make(chan error, 1)
	go func() {
		_, err := Exec{}.Output(ctx, Cmd{Name: "sh", NoTerminal: true,
			Args: []string{"-c", `sleep 1000 > "$1" & echo $! > "$2.new" && mv "$2.new" "$2"; wait`, "sh", fifo, pidFile}})
		ran <- err
	}()
	held, err := os.Open(fifo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(pidFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the program did not say its child's pid")
		}
	}
	cancel()
	if err := <-ran; err == nil {
		t.Error("the program's context ended, and it succeeded")
	}
	gone := make(chan struct{})
	go func() {
		_, _ = io.ReadAll(held)
		close(gone)
	}()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the program's child still runs 5 s after its context ended")
	}
}

// TestGroupCancelOfAnEndedProgram: the end of the context just after
// the program ended and was reaped is answered as the default Cancel
// answers it, os.ErrProcessDone, so Wait keeps the program's output (a
// signature already given) rather than failing on the group's kill; and
// no group is killed, since the reaped program's number may be another
// group's by then.
func TestGroupCancelOfAnEndedProgram(t *testing.T) {
	if _, err := exec.LookPath("true"); err != nil {
		t.Skip("SKIPPED — NOT TESTED HERE: no true to run")
	}
	cmd := exec.Command("true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	var killed []int
	kill := func(pid int, _ syscall.Signal) error {
		killed = append(killed, pid)
		return nil
	}
	if err := groupCancel(cmd, kill)(); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("the cancel of a program reaped: %v; want os.ErrProcessDone, as the default Cancel's", err)
	}
	if len(killed) != 0 {
		t.Errorf("the cancel of a program reaped killed %v; want nothing killed", killed)
	}
}
