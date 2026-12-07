package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunHealthcheck(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	// No credentials: the probe must not need them.
	env := []string{"MCP_HOST=0.0.0.0", "MCP_PORT=" + port}

	var errOut bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, env, &bytes.Buffer{}, &errOut); code != exitOK {
		t.Fatalf("ready server: exit = %d, stderr = %s", code, errOut.String())
	}
	status = http.StatusServiceUnavailable
	if code := run(context.Background(), []string{"-healthcheck"}, env, &bytes.Buffer{}, &errOut); code != exitRuntime {
		t.Errorf("shutting-down server: exit = %d, want %d", code, exitRuntime)
	}
	srv.Close()
	if code := run(context.Background(), []string{"-healthcheck"}, env, &bytes.Buffer{}, &errOut); code != exitRuntime {
		t.Errorf("stopped server: exit = %d, want %d", code, exitRuntime)
	}
}

func TestRunHealthcheckInvalidListenSettings(t *testing.T) {
	var errOut bytes.Buffer
	if code := run(context.Background(), []string{"-healthcheck"}, []string{"MCP_PORT=0"}, &bytes.Buffer{}, &errOut); code != exitUsage {
		t.Errorf("exit = %d, want %d", code, exitUsage)
	}
}
