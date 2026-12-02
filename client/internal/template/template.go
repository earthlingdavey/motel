// Package template writes out the examples the client carries, at the
// client's own commit: examples/box, the start of an operator's box
// repository, and examples/node, the start of a Node app. It is the
// only part of the client that writes a file.
package template

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/smallhoursorg/motel/examples/box"
	"github.com/smallhoursorg/motel/examples/node"
)

// A template is an example's files, and which of them are executable.
type template struct {
	files      fs.FS
	executable []string
}

var templates = map[string]template{
	"box":  {box.Files, box.Executable},
	"node": {node.Files, node.Executable},
}

// ErrNotEmpty is dir holding anything already: nothing was written.
var ErrNotEmpty = errors.New("not empty")

// Write writes the template name into dir, which is made when it does
// not exist and must be empty when it does, and returns the paths
// written, slash-separated and relative to dir. Files and directories
// are made with the modes git gives a checkout, less the umask. An
// error after the first file leaves dir holding part of the template.
func Write(name, dir string) ([]string, error) {
	t, ok := templates[name]
	if !ok {
		return nil, fmt.Errorf("no template %q", name)
	}
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(dir, 0o777); err != nil { //nolint:gosec // a checkout's modes, as git makes them: the umask decides
			return nil, err
		}
	case err != nil:
		return nil, err
	case len(entries) > 0:
		return nil, ErrNotEmpty
	}
	var written []string
	err = fs.WalkDir(t.files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		to := filepath.Join(dir, filepath.FromSlash(path))
		if d.IsDir() {
			return os.Mkdir(to, 0o777) //nolint:gosec // as above
		}
		mode := os.FileMode(0o666)
		if slices.Contains(t.executable, path) {
			mode = 0o777
		}
		if err := copyFile(t.files, path, to, mode); err != nil {
			return err
		}
		written = append(written, path)
		return nil
	})
	return written, err
}

func copyFile(files fs.FS, path, to string, mode os.FileMode) error {
	in, err := files.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // a path of the template's, under the directory the command was given
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
