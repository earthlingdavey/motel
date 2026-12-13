package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ReleasesLatest is the page whose redirect names the release GitHub
// marks latest: the one the install block in client/README.md reads.
const ReleasesLatest = "https://github.com/smallhoursorg/motel/releases/latest"

// ReleaseWait bounds the latest release's request.
const ReleaseWait = 2 * time.Second

// Latest asks latest, a releases/latest page, for the latest release:
// the tag its redirect names, held to the release grammar whoami's
// version is (releaseRe). Of the rest of the answer only the status
// code is read, and said in an error when it is no redirect; the body
// is not read. The request carries nothing of the box or of this
// client's release. A ctx ended before
// the wait is its own error, which no line says.
func Latest(ctx context.Context, rt http.RoundTripper, latest string) (string, error) {
	u, err := url.Parse(latest)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, "/latest") {
		return "", errors.New("motel's own address for it is not a releases page")
	}
	ctx, cancel := context.WithTimeout(ctx, ReleaseWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latest, nil)
	if err != nil {
		return "", errors.New("motel's own address for it is not a releases page")
	}
	resp, err := NewHTTP(rt).Do(req)
	if err != nil {
		var (
			verify  *tls.CertificateVerificationError
			unknown x509.UnknownAuthorityError
		)
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return "", fmt.Errorf("no answer within %d s", int(ReleaseWait/time.Second))
		case ctx.Err() != nil:
			return "", ctx.Err()
		case errors.As(err, &verify), errors.As(err, &unknown):
			return "", errors.New("its certificate did not verify")
		}
		return "", errors.New("no answer: no network, or the connection failed")
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return "", fmt.Errorf("it answered %d, not a redirect to a release", resp.StatusCode)
	}
	// The one place a redirect may go: the same host's page of one
	// release, .../releases/tag/<tag>. A tag escaped in the path is
	// decoded first, so it is held to the grammar as the tag it names.
	loc, err := resp.Location()
	want := strings.TrimSuffix(u.Path, "latest") + "tag/"
	if err != nil || loc.Scheme != u.Scheme || loc.Host != u.Host || loc.RawQuery != "" || loc.Fragment != "" || !strings.HasPrefix(loc.Path, want) {
		return "", errors.New("it pointed somewhere other than a release's page")
	}
	tag := strings.TrimPrefix(loc.Path, want)
	if !releaseRe.MatchString(tag) {
		return "", errors.New("the tag it named is not a release")
	}
	return tag, nil
}

// SameRelease says whether a and b are one release: both of the
// release grammar, and equal but for a leading v. A dev build's
// version, (devel), is of no release and is never the same.
func SameRelease(a, b string) bool {
	return releaseRe.MatchString(a) && releaseRe.MatchString(b) && strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}
