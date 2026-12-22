package proxyconfig

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"
)

// machine is the machine the proxy runs on, as far as a config names
// things there: environment variables, certificate and secret files,
// folders to write to, and the time. A load reaches all of them through
// here, so one with a nil machine touches nothing (Peter, 2026-12-21).
type machine struct {
	lookupEnv func(string) (string, bool)
	now       time.Time
	// read are the files read or tried so far, each as it was just before.
	read map[string]fs.FileInfo
}

// note notes a file as it is just before it is read, so a change made
// while the load runs is seen by the next check.
func (m *machine) note(path string) {
	if _, noted := m.read[path]; !noted {
		m.read[path], _ = os.Stat(path)
	}
}

// readFile reads a certificate or key file, and notes it.
func (m *machine) readFile(path string) ([]byte, error) {
	m.note(path)
	return os.ReadFile(path) //nolint:gosec // the config names its certificate files
}

// maxReferenced is the most a file named by { file: } may hold. A setting
// is a token, a name or an address, never more than a few KiB, and a
// config sent over the network could name any file, such as /dev/zero.
const maxReferenced = 1 << 20

var errTooLarge = errors.New("too large")

// readSecret reads a file named by { file: }, which must hold at most
// maxReferenced bytes, and notes it.
func (m *machine) readSecret(path string) ([]byte, error) {
	m.note(path)
	f, err := os.Open(path) //nolint:gosec // the config names its secret files
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxReferenced+1))
	_ = f.Close() // only read, so closing loses nothing
	if err == nil && len(data) > maxReferenced {
		err = errTooLarge
	}
	return data, err
}

// readPair reads a certificate and its key, which must match and not have
// expired.
func (m *machine) readPair(label, certFile, keyFile string) (*tls.Certificate, error) {
	certPEM, certErr := m.readFile(certFile)
	keyPEM, keyErr := m.readFile(keyFile)
	if err := errors.Join(certErr, keyErr); err != nil {
		return nil, fmt.Errorf("%w: %s: the cert or key file cannot be read: %w", ErrInvalid, label, err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %s and %s are not a matching certificate and key: %w", ErrInvalid, label, certFile, keyFile, err)
	}
	if notAfter := cert.Leaf.NotAfter; m.now.After(notAfter) {
		return nil, fmt.Errorf("%w: %s: the certificate in %s expired on %s", ErrInvalid, label, certFile, notAfter.UTC().Format(time.RFC3339))
	}
	return &cert, nil
}

// makeWritable makes the folder with mode if it is missing, and checks
// that a file can be made in it.
func (*machine) makeWritable(dir string, mode fs.FileMode) error {
	// A folder that cannot be made shows in the check below.
	_ = os.MkdirAll(dir, mode)
	f, err := os.CreateTemp(dir, ".hotline-check-*")
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Remove(f.Name())
}
