//go:build race

package main

import (
	"net/http"
	"sync"
	"testing"
)

// TestQuietWritesOnlyWhatItChanges: a response with nothing of the
// software's in its headers passes quiet_headers, on every path that
// sends them, without a write to the map, which the race detector
// reports against the reads of another goroutine (DESIGN-moteld.md,
// Accepted residuals). A delete of a key the map does not hold is a
// write too.
func TestQuietWritesOnlyWhatItChanges(t *testing.T) {
	for name, handler := range map[string]func(w http.ResponseWriter) error{
		"written":   func(w http.ResponseWriter) error { _, err := w.Write([]byte("x")); return err },
		"unwritten": func(http.ResponseWriter) error { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			w := newSentWriter()
			w.h.Set("Content-Type", "text/plain")
			w.h.Set("Via", "1.1 upstream-proxy")
			w.h.Set("Cache-Status", "app; hit")
			done := make(chan struct{})
			var reader sync.WaitGroup
			reader.Go(func() {
				for {
					select {
					case <-done:
						return
					default:
						_ = w.h["Content-Type"]
					}
				}
			})
			for range 100 {
				if err := serveQuiet(t, w, func(w http.ResponseWriter, _ *http.Request) error { return handler(w) }); err != nil {
					t.Fatal(err)
				}
			}
			close(done)
			reader.Wait()
		})
	}
}
