//go:build !linux && !darwin

package setup

import "io"

func flushInput(io.Reader) {}
