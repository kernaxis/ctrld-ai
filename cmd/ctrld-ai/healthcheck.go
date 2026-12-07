package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

// healthcheckTimeout bounds the probe below the container HEALTHCHECK timeout.
const healthcheckTimeout = 2 * time.Second

// healthcheck probes the local readiness endpoint, for container runtimes
// whose image has no shell or HTTP client. It needs only the listen settings.
func healthcheck(ctx context.Context, environ []string, stderr io.Writer) int {
	target, err := config.ProbeURL(environ)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "healthcheck: %v\n", err)
		return exitRuntime
	}
	// The probe targets loopback: never route it through an HTTP proxy from
	// the environment.
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	res, err := client.Do(req)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "healthcheck: %v\n", err)
		return exitRuntime
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintf(stderr, "healthcheck: %s returned %s\n", target, res.Status)
		return exitRuntime
	}
	return exitOK
}
