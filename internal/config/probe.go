package config

import (
	"errors"
	"net"
	"net/url"
	"strconv"
)

// ProbeURL returns the readiness URL a local health probe should request. It
// reads only the listen settings, so a probe works without credentials, and it
// maps a wildcard listen address to the matching loopback address.
func ProbeURL(environ []string) (string, error) {
	l := loader{env: parseEnviron(environ)}
	host := l.str(envHost, defaultHost)
	port := l.port(envPort, defaultPort)
	l.validateHost(host)
	if err := errors.Join(l.errs...); err != nil {
		return "", err
	}
	switch host {
	case "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: ReadyzPath}
	return u.String(), nil
}
