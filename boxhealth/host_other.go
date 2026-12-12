//go:build !linux

package boxhealth

import "errors"

// moteld runs on Linux alone; this lets the package build elsewhere.

func kernelRelease() (string, error) { return "", errors.New("not Linux") }
