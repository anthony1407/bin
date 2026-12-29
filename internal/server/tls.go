package server

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

const (
	// certCheckEvery is how often the certificate files are looked at again.
	certCheckEvery = time.Minute
	// certWarnBefore is how long before it expires a certificate is warned about.
	certWarnBefore = 7 * 24 * time.Hour
)

// Certificate is a TLS certificate read from two PEM files. It is read again
// when they change, so a renewed one is served without a restart.
type Certificate struct {
	certFile, keyFile string
	log               *slog.Logger
	now               func() time.Time

	mu      sync.Mutex
	cert    *tls.Certificate
	stamp   string    // which files cert came from
	checked time.Time // when the files were last looked at
	failed  string    // the last reload error, logged once
	warned  bool      // the coming expiry of cert was logged
}

// LoadCertificate reads a certificate (with its chain) and its private key.
func LoadCertificate(certFile, keyFile string, log *slog.Logger) (*Certificate, error) {
	c := &Certificate{certFile: certFile, keyFile: keyFile, log: log, now: time.Now}
	if err := c.load(); errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("%w (the user bin runs as must be able to read both files)", err)
	} else if err != nil {
		return nil, err
	}
	c.checked = c.now()
	c.warnExpiry()
	return c, nil
}

// load reads both files. On error the current certificate stays.
func (c *Certificate) load() error {
	stamp, err := c.fileStamp() // before reading: a later change is seen next time
	if err != nil {
		return err
	}
	if stamp == c.stamp {
		return nil
	}
	cert, err := tls.LoadX509KeyPair(c.certFile, c.keyFile)
	if err != nil {
		return err
	}
	c.cert, c.stamp, c.warned = &cert, stamp, false
	return nil
}

func (c *Certificate) fileStamp() (string, error) {
	var stamp string
	for _, name := range []string{c.certFile, c.keyFile} {
		fi, err := os.Stat(name)
		if err != nil {
			return "", err
		}
		stamp += fmt.Sprintf("%d/%d;", fi.ModTime().UnixNano(), fi.Size())
	}
	return stamp, nil
}

// get returns the certificate to serve, looking at the files first when it is
// time. A renewal that cannot be used, or is half written, leaves the current
// one in place and is tried again.
func (c *Certificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.now(); now.Sub(c.checked) >= certCheckEvery {
		c.checked = now
		old := c.cert
		if err := c.load(); err != nil {
			if err.Error() != c.failed {
				c.log.Warn("the TLS certificate changed but cannot be read; still serving the previous one", "err", err)
				c.failed = err.Error()
			}
		} else {
			c.failed = ""
			if c.cert != old {
				c.log.Info("TLS certificate reloaded", "expires", c.cert.Leaf.NotAfter.UTC().Format(time.DateOnly))
			}
		}
		c.warnExpiry()
	}
	return c.cert, nil
}

func (c *Certificate) warnExpiry() {
	if expires := c.cert.Leaf.NotAfter; !c.warned && c.now().After(expires.Add(-certWarnBefore)) {
		c.log.Warn("the TLS certificate expires soon or has expired; clients refuse an expired one",
			"file", c.certFile, "expires", expires.UTC())
		c.warned = true
	}
}

// Expires returns when the certificate being served expires.
func (c *Certificate) Expires() time.Time {
	cert, _ := c.get(nil)
	return cert.Leaf.NotAfter
}

// config is what a listener needs to serve HTTPS with the certificate.
func (c *Certificate) config() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: c.get}
}
