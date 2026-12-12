//go:build !linux

package boxhealth

import (
	"errors"
	"time"
)

// moteld runs on Linux alone; this lets the package build elsewhere.

func changeTime(string) (time.Time, error) { return time.Time{}, errors.New("not Linux") }
