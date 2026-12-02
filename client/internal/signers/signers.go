// Package signers is `motel signer add`: a person's ssh key into the
// signer list of every box in the box repository, and the checkout set
// to sign its commits with that key. A box applies a commit only if a
// key its running Caddyfile lists signed it, and every commit before it
// back to the one the box runs (examples/box/README.md).
//
// A repository made from the box template before this command keeps
// its own bin/signer, which wrote the same bytes: the line, its place,
// the staging rule and the git config are that script's, so a box
// repository holds one form whichever wrote it. The readers of each
// box's secrets are the repository's own bin/secrets', which this
// runs.
package signers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// MaxPrincipal bounds a principal, as box/proof's MaxPrincipal does.
const MaxPrincipal = 256

// ValidPrincipal is a principal as a box reads one (box/proof,
// principalRE and MaxPrincipal): letters, digits and . _ @ + -, at most
// MaxPrincipal bytes.
func ValidPrincipal(s string) bool {
	return s != "" && len(s) <= MaxPrincipal && principalChars(s)
}

func principalChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune("._@+-", rune(c)) {
			return false
		}
	}
	return true
}

// Refusal is a refusal before anything was written.
type Refusal struct{ Message string }

func (e *Refusal) Error() string { return e.Message }

// Add is one run of `motel signer add`.
type Add struct {
	// Key is the public key file as named, "" for the default; Principal
	// likewise.
	Key, Principal string
	// Dir is the working directory, Home the home directory.
	Dir, Home string
	Run       local.Runner
	// Stdout takes what is done, a line each; Stderr, what bin/secrets
	// says there.
	Stdout, Stderr io.Writer
}

// marker is the line a signer line goes under: grep's and awk's
// [[:space:]] around it, a carriage return among them.
var marker = regexp.MustCompile(`^[[:space:]]*# signers[[:space:]]*$`)

// boxPath is a box's Caddyfile as git lists it from the top.
var boxPath = regexp.MustCompile(`^[^/]+/Caddyfile$`)

func refuse(format string, a ...any) error { return &Refusal{Message: fmt.Sprintf(format, a...)} }

func say(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, "signer: "+format+"\n", a...) }

// Do runs it. A *Refusal is returned before anything is written.
func (a Add) Do(ctx context.Context) error {
	// git says why it found no repository: a safe.directory refusal is
	// one, in a repository.
	out, err := a.Run.Output(ctx, local.Cmd{Name: "git", Args: []string{"rev-parse", "--show-toplevel"}, Dir: a.Dir, Stderr: a.Stderr})
	top := strings.TrimSpace(string(out))
	if err != nil || top == "" {
		if e := ended(ctx, "git rev-parse", err); e != nil {
			return refusing(e)
		}
		if local.NotInstalled(err) {
			return refuse("git is not installed here, and a box repository is one")
		}
		return refuse("not in a git repository: run this in your box repository, the one made from the box template")
	}

	key := a.Key
	if key == "" {
		key = filepath.Join(a.Home, ".ssh", "id_ed25519.pub")
	}
	if strings.HasPrefix(key, "~/") {
		key = filepath.Join(a.Home, key[2:])
	}
	if !filepath.IsAbs(key) {
		key = filepath.Join(a.Dir, key)
	}
	shown := termtext.From(key)
	if fi, err := os.Stat(key); err != nil || !fi.Mode().IsRegular() {
		return refuse("no key at %s: make one with ssh-keygen -t ed25519 (or -t ed25519-sk for a hardware key), or name yours with --key path/to/key.pub", shown)
	}
	if !strings.HasSuffix(key, ".pub") {
		return refuse("--key is the public half, the .pub file beside %s", shown)
	}
	body, err := os.ReadFile(key) //nolint:gosec // G304: the key the person named
	if err != nil {
		return refuse("%s: %s", shown, termtext.From(err.Error()))
	}
	typ, b64 := pubFields(body)
	switch {
	case slices.Contains(wire.SignerKeyTypes, typ):
	case slices.Contains(wire.ECDSASignerKeyTypes, typ), strings.HasPrefix(typ, "ecdsa-sha2-nistp"):
		return refuse("%s is an %s key, which a box no longer takes: an ECDSA signature has two forms that verify alike, so one signed commit would have two ids. Make an ed25519 key (ssh-keygen -t ed25519, or -t ed25519-sk for a hardware key) and name it with --key path/to/key.pub", shown, termtext.From(typ))
	default:
		return refuse("%s is not an SSH public key of a type a box takes (%s)", shown, strings.Join(wire.SignerKeyTypes, ", "))
	}
	if b64 == "" || strings.Trim(b64, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") != "" {
		return refuse("%s: the key's base64 is malformed", shown)
	}
	// The key itself, read by what signs with it, before anything is
	// written: a malformed one would only be refused later, by bin/check.
	if _, err := a.Run.Output(ctx, local.Cmd{Name: "ssh-keygen", Args: []string{"-l", "-f", key}, Dir: top}); err != nil {
		if e := ended(ctx, "ssh-keygen", err); e != nil {
			return refusing(e)
		}
		if local.NotInstalled(err) {
			return refuse("ssh-keygen is not installed here: it comes with OpenSSH, which signs the commits")
		}
		return refuse("%s: ssh-keygen cannot read it as a public key", shown)
	}

	principal := a.Principal
	if principal == "" {
		principal = local.GitConfig(ctx, a.Run, top, "user.email")
	}
	if principal == "" {
		return refuse("no principal: name one with --principal you@example.com, or set git config user.email")
	}
	if !principalChars(principal) {
		return refuse("principal %s: letters, digits and . _ @ + - only; name another with --principal", termtext.Quote(principal))
	}
	if len(principal) > MaxPrincipal {
		return refuse("principal: at most %d bytes", MaxPrincipal)
	}

	all, err := a.boxes(ctx, top)
	if err != nil {
		return err
	}
	// One tracked but deleted here is on its way out.
	boxes := slices.DeleteFunc(all, func(f string) bool {
		_, err := os.Stat(filepath.Join(top, f))
		return err != nil
	})
	if len(boxes) == 0 {
		return refuse("no box here: a box is <host>/Caddyfile at the top of the repository")
	}
	files := map[string][]byte{}
	for _, f := range boxes {
		b, err := os.ReadFile(filepath.Join(top, f)) //nolint:gosec // G304: a box's Caddyfile, as git lists it
		if err != nil {
			return refuse("%s: %s", termtext.From(f), termtext.From(err.Error()))
		}
		if !slices.ContainsFunc(lines(b), func(l []byte) bool { return marker.Match(l) }) {
			return refuse("%s has no '# signers' line: put one inside its box block, where the signer lines go", termtext.From(f))
		}
		files[f] = b
	}
	// Each box's recipients file, which the key joins below, checked
	// before anything here is written, so a refusal leaves no box half
	// done.
	if err := a.secrets(ctx, top, "guard-readers"); err != nil {
		if errors.Is(err, errInterrupted) {
			return err
		}
		return refuse("%s; nothing is written", err)
	}

	// Set when the key joins a box that lists a signer already: a box
	// that runs always does, and applies the commit that adds the key
	// only if one of them signed it.
	running := false
	written := false
	line := "signer " + principal + " " + typ + " " + b64
	for _, f := range boxes {
		shownF := termtext.From(f)
		if listed, ok := listedAs(files[f], b64); ok {
			say(a.Stdout, "%s already lists this key, as %s", shownF, termtext.From(listed))
			continue
		}
		if hasSigner(files[f]) {
			running = true
		}
		// Staged afterwards only if the file is committed and has no
		// other edits, staged or not: the commit that adds a signer
		// carries that line and nothing more.
		clean := true
		for _, args := range [][]string{{"ls-files", "--error-unmatch", "--", f}, {"diff", "--quiet", "--", f}, {"diff", "--cached", "--quiet", "--", f}} {
			edited, err := a.edited(ctx, top, args...)
			switch {
			case errors.Is(err, errInterrupted):
				return err
			case err != nil && !written:
				return refuse("%s; nothing is written", termtext.From(err.Error()))
			case err != nil:
				return fmt.Errorf("%w; each box said above to be added has the line", err)
			}
			if edited {
				clean = false
				break
			}
		}
		if ctx.Err() != nil {
			return errInterrupted
		}
		path := filepath.Join(top, f)
		tmp := path + ".signer-tmp"
		// The mode a new file gets under the umask: a Caddyfile is no
		// secret.
		err := os.WriteFile(tmp, insert(files[f], line), 0o666) //nolint:gosec // G306: as above
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			_ = os.Remove(tmp)
			said := "each box said above to be added has the line"
			if !written {
				said = "no box is written"
			}
			return fmt.Errorf("%s: %w; %s", shownF, err, said)
		}
		written = true
		say(a.Stdout, "added %s (%s) to %s", principal, typ, shownF)
		if !clean {
			say(a.Stdout, "%s has other edits, or is not committed yet, so it is not staged: git add -p it", shownF)
			continue
		}
		if err := a.gitSaying(ctx, top, "add", "--", f); err != nil {
			say(a.Stdout, "%s is not staged: git add it", shownF)
			if errors.Is(ended(ctx, "git add", err), errInterrupted) {
				return errInterrupted
			}
			return fmt.Errorf("git add %s: %w; each box said above to be added has the line", shownF, err)
		}
	}

	// The same key as a reader of each box's secrets, where a box has
	// some, when age can encrypt to it; bin/secrets says what to do
	// instead when it cannot. age reads only with a key file, not
	// through an agent.
	priv := strings.TrimSuffix(key, ".pub")
	holder := "agent"
	if fi, err := os.Stat(priv); err == nil && fi.Mode().IsRegular() {
		holder = "file"
	}
	if err := a.secrets(ctx, top, "add-reader", principal, typ, b64, holder); err != nil {
		said := "the boxes list the key"
		if written {
			said = "the signer lines are written"
		}
		return fmt.Errorf("%s, but this checkout does not sign with the key yet: %w; run motel signer add again once that is fixed", said, err)
	}

	// git signs with the private key file when there is one beside the
	// .pub, and with ssh-agent's copy of the .pub's key when there is
	// not.
	signing := key
	if holder == "file" {
		signing = priv
	}
	for _, kv := range [][2]string{{"gpg.format", "ssh"}, {"user.signingkey", signing}, {"commit.gpgsign", "true"}} {
		if err := a.gitSaying(ctx, top, "config", kv[0], kv[1]); err != nil {
			if errors.Is(ended(ctx, "git config", err), errInterrupted) {
				return errInterrupted
			}
			return fmt.Errorf("git config %s: %w", kv[0], err)
		}
	}
	say(a.Stdout, "commits from this checkout are signed with %s", termtext.From(signing))
	if running {
		say(a.Stdout, "on a box that already runs, the commit that adds you must be signed by a signer it lists:")
		say(a.Stdout, "commit what this staged with git commit --no-gpg-sign and hand the branch to one (README.md, Adding a signer)")
	}
	return nil
}

// pubFields is a public key file's first line as sh's read splits it:
// at spaces and tabs, the type and the base64.
func pubFields(b []byte) (typ, b64 string) {
	first, _, _ := bytes.Cut(b, []byte("\n"))
	f := strings.FieldsFunc(string(first), func(r rune) bool { return r == ' ' || r == '\t' })
	if len(f) > 0 {
		typ = f[0]
	}
	if len(f) > 1 {
		b64 = f[1]
	}
	return typ, b64
}

// boxes are the boxes' Caddyfiles, relative to top: every
// <host>/Caddyfile tracked or about to be, in byte order, as bin/check
// and bin/secrets list them.
func (a Add) boxes(ctx context.Context, top string) ([]string, error) {
	out, err := a.Run.Output(ctx, local.Cmd{Name: "git", Args: []string{"-c", "core.quotePath=false", "ls-files", "--cached", "--others", "--exclude-standard"}, Dir: top})
	if e := ended(ctx, "git ls-files", err); e != nil {
		return nil, refusing(e)
	}
	if err != nil {
		return nil, refuse("git ls-files: %s", termtext.From(err.Error()))
	}
	var boxes []string
	for _, f := range strings.Split(string(out), "\n") {
		if boxPath.MatchString(f) {
			boxes = append(boxes, f)
		}
	}
	slices.Sort(boxes)
	return slices.Compact(boxes), nil
}

// errInterrupted is a run stopped by an interrupt: the client's own, or
// one that reached a program it ran first, as a ctrl-c reaches the whole
// process group.
var errInterrupted = fmt.Errorf("interrupted: %w", context.Canceled)

// ended is how a program that failed ended, when its exit says nothing
// of its own: errInterrupted for an interrupt (the signals a terminal or
// a session's end send), and any other signal, a crash or the kernel's
// OOM kill, by its name. nil is an exit, for the caller to read.
func ended(ctx context.Context, name string, err error) error {
	if ctx.Err() != nil {
		return errInterrupted
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return nil
	}
	ws, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return nil
	}
	switch sig := ws.Signal(); sig {
	case syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP:
		return errInterrupted
	default:
		return fmt.Errorf("%s was killed by signal %d (%s)", name, int(sig), sig)
	}
}

// refusing is how ended's answer stops a run before anything is
// written: an interrupt as itself, a signal as a refusal.
func refusing(e error) error {
	if errors.Is(e, errInterrupted) {
		return e
	}
	return refuse("%s", e)
}

// edited runs a git that answers by its exit, 1 for yes. Any other end
// stops the run: a git ended by a signal, or one that failed, says
// nothing of the file.
func (a Add) edited(ctx context.Context, top string, args ...string) (bool, error) {
	// git's words are kept for a failure, and dropped for a yes: an
	// untracked file's is an error line.
	var said bytes.Buffer
	_, err := a.Run.Output(ctx, local.Cmd{Name: "git", Args: args, Dir: top, Stderr: &said})
	var exit *exec.ExitError
	switch {
	case err == nil:
		return false, nil
	case ended(ctx, "git "+args[0], err) != nil:
		return false, ended(ctx, "git "+args[0], err)
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return true, nil
	case said.Len() > 0:
		return false, fmt.Errorf("git %s: %w: %s", args[0], err, strings.ReplaceAll(strings.TrimSpace(said.String()), "\n", "; "))
	}
	return false, fmt.Errorf("git %s: %w", args[0], err)
}

// gitSaying is git for a write: what git says on stderr, the reason it
// failed, reaches the person.
func (a Add) gitSaying(ctx context.Context, top string, args ...string) error {
	_, err := a.Run.Output(ctx, local.Cmd{Name: "git", Args: args, Dir: top, Stderr: a.Stderr})
	return err
}

// secrets runs the repository's own bin/secrets, which keeps each box's
// readers; what it says goes to the person as it says it.
func (a Add) secrets(ctx context.Context, top string, args ...string) error {
	out, err := a.Run.Output(ctx, local.Cmd{Name: filepath.Join(top, "bin", "secrets"), Args: args, Dir: top, Stderr: a.Stderr})
	_, _ = a.Stdout.Write(out)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case ended(ctx, "bin/secrets "+args[0], err) != nil:
		return ended(ctx, "bin/secrets "+args[0], err)
	case errors.As(err, &exit):
		return fmt.Errorf("bin/secrets %s stopped, saying why above", args[0])
	case (errors.Is(err, fs.ErrNotExist) || local.NotInstalled(err)) && !exists(filepath.Join(top, "bin", "secrets")):
		return errors.New("this repository has no bin/secrets, the box template's script that keeps the readers of each box's secrets")
	}
	return fmt.Errorf("bin/secrets %s: %s", args[0], termtext.From(err.Error()))
}

// exists says whether anything is at p: a script there that cannot
// start (its interpreter missing, a CR after it) is not a missing one.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// lines are b's lines as awk reads its records: split at each line
// feed, a last line without one still a line.
func lines(b []byte) [][]byte {
	ls := bytes.Split(b, []byte("\n"))
	if len(ls) > 0 && len(ls[len(ls)-1]) == 0 {
		ls = ls[:len(ls)-1]
	}
	return ls
}

// awkFields are a line's fields as awk's default FS splits them.
func awkFields(l []byte) []string {
	return strings.FieldsFunc(string(l), func(r rune) bool { return r == ' ' || r == '\t' })
}

// listedAs is the principal of the first signer line whose key is b64:
// the same key twice would be one person under two names.
func listedAs(b []byte, b64 string) (string, bool) {
	for _, l := range lines(b) {
		if f := awkFields(l); len(f) >= 4 && f[0] == "signer" && f[3] == b64 {
			return f[1], true
		}
	}
	return "", false
}

func hasSigner(b []byte) bool {
	for _, l := range lines(b) {
		if f := awkFields(l); len(f) > 0 && f[0] == "signer" {
			return true
		}
	}
	return false
}

// insert is b with line under its first marker, at the marker's indent,
// every line ending in a line feed.
func insert(b []byte, line string) []byte {
	var out bytes.Buffer
	done := false
	for _, l := range lines(b) {
		out.Write(l)
		out.WriteByte('\n')
		if !done && marker.Match(l) {
			out.Write(l[:bytes.IndexByte(l, '#')])
			out.WriteString(line)
			out.WriteByte('\n')
			done = true
		}
	}
	return out.Bytes()
}
