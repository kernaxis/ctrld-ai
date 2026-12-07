package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	authToken = "inbound-token-0123456789abcdefghijkl"
	readToken = "api.read-token-value"
)

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-version"}, nil, &out, &errOut); code != exitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "ctrld-ai dev") {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestRunRejectsBadUsage(t *testing.T) {
	for _, args := range [][]string{{"-nope"}, {"extra"}} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, nil, &out, &errOut); code != exitUsage {
			t.Errorf("args %v: exit = %d, want %d", args, code, exitUsage)
		}
	}
}

func TestRunInvalidConfiguration(t *testing.T) {
	var out, errOut bytes.Buffer
	env := []string{"MCP_AUTH_TOKEN=short-secret-value"}
	if code := run(context.Background(), nil, env, &out, &errOut); code != exitUsage {
		t.Fatalf("exit = %d, want %d", code, exitUsage)
	}
	if !strings.Contains(errOut.String(), "CONTROLD_API_TOKEN_READ is required") {
		t.Errorf("stderr = %s", errOut.String())
	}
	if strings.Contains(errOut.String(), "short-secret-value") {
		t.Error("configuration error leaked a secret")
	}
}

// fakeControlD answers every upstream request in-process. Each request
// gets status; the body is a minimal envelope for /users and an empty object
// elsewhere.
type fakeControlD struct {
	status int
	err    error
}

func (f fakeControlD) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	body := `{"success":true,"body":{}}`
	if f.status == http.StatusOK && r.URL.Path == "/users" {
		body = `{"success":true,"body":{"PK":"user0001","stats_endpoint":"region1"}}`
	} else if f.status != http.StatusOK {
		body = `{"success":false,"error":{"message":"denied","code":401}}`
	}
	return &http.Response{
		StatusCode: f.status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}, nil
}

func useFakeControlD(t *testing.T, f fakeControlD) {
	t.Helper()
	upstreamTransport = f
	t.Cleanup(func() { upstreamTransport = nil })
}

func TestRunRejectedToken(t *testing.T) {
	useFakeControlD(t, fakeControlD{status: http.StatusUnauthorized})
	env := []string{"MCP_AUTH_TOKEN=" + authToken, "CONTROLD_API_TOKEN_READ=" + readToken}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), nil, env, &out, &errOut); code != exitRuntime {
		t.Fatalf("exit = %d, want %d; stderr = %s", code, exitRuntime, errOut.String())
	}
	if !strings.Contains(errOut.String(), "Control D rejected the API token") {
		t.Errorf("stderr = %s", errOut.String())
	}
	if strings.Contains(errOut.String(), readToken) {
		t.Error("logs leak the token")
	}
}

func TestRunServesAndStops(t *testing.T) {
	useFakeControlD(t, fakeControlD{status: http.StatusOK})
	serveAndStop(t, "Control D token accepted")
}

func TestRunServesWhenControlDIsUnreachable(t *testing.T) {
	useFakeControlD(t, fakeControlD{err: errors.New("connection refused")})
	serveAndStop(t, "cannot verify the Control D token")
}

func serveAndStop(t *testing.T, wantLog string) {
	t.Helper()
	// Reserve a free port, release it and let run bind it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	env := []string{
		"MCP_HOST=127.0.0.1",
		"MCP_PORT=" + strconv.Itoa(port),
		"MCP_AUTH_TOKEN=" + authToken,
		"CONTROLD_API_TOKEN_READ=" + readToken,
		"CONTROLD_UNKNOWN_SETTING=1",
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, nil, env, &out, &errOut) }()

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("server never listened: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()

	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("exit = %d, stderr = %s", code, errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop after cancellation")
	}
	logs := errOut.String()
	for _, want := range []string{"starting ctrld-ai", "configuration warning", "CONTROLD_UNKNOWN_SETTING", wantLog, "ctrld-ai stopped"} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs miss %q:\n%s", want, logs)
		}
	}
	for _, secret := range []string{authToken, readToken} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs leak a secret:\n%s", logs)
		}
	}
}
