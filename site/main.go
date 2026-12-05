// Command site serves motel's homepage. It is an ordinary motel app:
// it listens on the unix socket in $SOCKET (127.0.0.1:8000 when that is
// unset), answers GET /health once it can serve, finishes the requests
// in flight on SIGTERM, and writes nothing to disk. The page is
// assembled once at start, from page.html and the screens' data; if it
// cannot be, the binary exits before it listens.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// grace is how long requests in flight get after SIGTERM: under
// motel's default grace of 10 s, after which the unit is killed.
const grace = 8 * time.Second

func main() {
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, "site:", err)
		os.Exit(1)
	}
}

func start() error {
	// Before anything else, so that a SIGTERM while the page is built
	// ends the start, not the process.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	s, err := assemble()
	if err != nil {
		return err
	}
	ln, err := listen(os.Getenv("SOCKET"))
	if err != nil {
		return err
	}
	of := "main, no release stamped in"
	if release != "" {
		of = "release " + release
	}
	if s.noindex {
		of += ", not to be indexed"
	}
	log.Printf("site: serving the page of %s, on %s", of, ln.Addr())
	return run(ctx, ln, s)
}

// noindexVar is set to 1 in the dev copy's app block on its server
// (site/README.md, "Set up by hand"), so that no search engine lists
// that copy.
const noindexVar = "SITE_NOINDEX"

// noIndex reads noindexVar's value: unset or empty, the site is
// indexed as any; 1, it is not. Anything else stops the binary at
// start, so that a typo can neither leave the dev copy indexed nor
// quietly take the real site out of search.
func noIndex(v string) (bool, error) {
	switch v {
	case "":
		return false, nil
	case "1":
		return true, nil
	}
	return false, fmt.Errorf("%s is %q: set it to 1, or leave it unset", noindexVar, v)
}

// assemble builds the page this binary serves, of the release stamped
// in, if any, and not to be indexed when noindexVar says so.
func assemble() (*site, error) {
	s, err := build(files, release)
	if err != nil {
		return nil, fmt.Errorf("the page did not assemble: %w", err)
	}
	if s.noindex, err = noIndex(os.Getenv(noindexVar)); err != nil {
		return nil, err
	}
	return s, nil
}

func listen(socket string) (net.Listener, error) {
	if socket != "" {
		return net.Listen("unix", socket)
	}
	return net.Listen("tcp", "127.0.0.1:8000")
}

// run serves on ln until ctx ends, then stops taking connections and
// waits up to grace for the requests in flight.
func run(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	err := srv.Shutdown(sctx)
	if serr := <-served; !errors.Is(serr, http.ErrServerClosed) {
		return serr
	}
	return err
}
