// Package specfetch gets an API spec from its web address, with the other files it
// points to.
package specfetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"hotline-control-plane/internal/specarchive"
	"hotline-control-plane/internal/specs"
	"hotline-spec-convert/join"
)

// longest is how long all files of a spec may take together.
const longest = 90 * time.Second

const maxRedirects = 5

// What is said of an address, after its name. None of it tells how the network of the
// control plane is made.
var (
	errTooLarge   = errors.New("with it, the files are larger than 10 MiB")
	errTooMany    = fmt.Errorf("it is one too many: a spec may have %d files", specarchive.MaxFiles)
	errTooLate    = errors.New("it did not come in time")
	errNoTrust    = errors.New("its certificate is not valid")
	errNoAnswer   = errors.New("it cannot be reached")
	errRedirects  = errors.New("it leads on to other addresses too often")
	errNotWhole   = errors.New("it did not arrive whole")
	errStatus     = errors.New("it answered with status")
	errNotAllowed = errors.New("it leads to an address that is not https")
)

// Fetcher gets specs.
type Fetcher struct{ client http.Client }

// New makes a Fetcher that connects as transport does. PublicOnly is the one for users.
func New(transport http.RoundTripper) *Fetcher {
	return &Fetcher{http.Client{Transport: transport, CheckRedirect: func(next *http.Request, before []*http.Request) error {
		if len(before) > maxRedirects {
			return errRedirects
		}
		if specs.CheckAddress(next.URL.String()) != nil {
			return errNotAllowed
		}
		return nil
	}}}
}

// Fetch gets the spec at an address. When it points to other files, those come too, and
// all are in one archive, as specarchive writes it. So is a file that names itself. The error says what is wrong in
// words for the user.
func (f *Fetcher) Fetch(ctx context.Context, address string) ([]byte, error) {
	within, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	var files []specarchive.File
	left := int64(specarchive.MaxSize)
	get := func(address string) ([]byte, string, error) {
		if len(files) == specarchive.MaxFiles {
			return nil, "", errTooMany
		}
		content, really, err := f.get(within, address, left)
		if err != nil {
			return nil, "", err
		}
		left -= int64(len(content))
		files = append(files, specarchive.File{Address: address, Really: really, Content: content})
		return content, really, nil
	}
	first, really, err := get(address)
	if err != nil {
		err = fmt.Errorf("%s: %w", address, err)
	} else {
		// It is joined again for each check, from what is kept. Here it only finds
		// the files.
		_, _, err = join.Files(really, first, get)
	}
	switch {
	case err != nil:
		return nil, err
	case len(files) == 1:
		// Only an archive keeps the address, which the file needs when it names itself.
		if _, _, err := join.Files("", first, noFile); err == nil {
			return first, nil
		}
	}
	return specarchive.Write(files)
}

func noFile(string) ([]byte, string, error) { return nil, "", errNoAnswer }

// get gets a file, and says where it really is when the address leads on.
func (f *Fetcher) get(ctx context.Context, address string, most int64) (content []byte, really string, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || specs.CheckAddress(address) != nil {
		return nil, "", specs.ErrAddress
	}
	request.Header.Set("User-Agent", "hotline-control-plane")
	response, err := f.client.Do(request)
	if err != nil {
		return nil, "", told(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%w %d", errStatus, response.StatusCode)
	}
	content, err = io.ReadAll(io.LimitReader(response.Body, most+1))
	switch {
	case ctx.Err() != nil:
		return nil, "", errTooLate
	case err != nil:
		return nil, "", errNotWhole
	case int64(len(content)) > most:
		return nil, "", errTooLarge
	}
	return content, response.Request.URL.String(), nil
}

// told says in words for the user why a call failed.
func told(err error) error {
	for _, ours := range []error{errNotPublic, errRedirects, errNotAllowed} {
		if errors.Is(err, ours) {
			return ours
		}
	}
	var late *url.Error
	var name *net.DNSError
	var trust *tls.CertificateVerificationError
	switch {
	case errors.As(err, &late) && late.Timeout():
		return errTooLate
	case errors.As(err, &name):
		// Whether our own network knows the name is nothing for users.
		return errNotPublic
	case errors.As(err, &trust):
		return errNoTrust
	}
	return errNoAnswer
}
