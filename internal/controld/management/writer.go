package management

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// ErrWritesDisabled is returned when a Writer is requested without an active
// WRITE token.
var ErrWritesDisabled = errors.New("management: writes are disabled (no CONTROLD_API_TOKEN_WRITE, or CONTROLD_DISABLE_WRITE=true)")

// ErrDestructiveDisabled is returned when destructive operations are
// requested without CONTROLD_ENABLE_DESTRUCTIVE.
var ErrDestructiveDisabled = errors.New("management: destructive operations are disabled (CONTROLD_ENABLE_DESTRUCTIVE is not set)")

// Writer performs mutations with the WRITE token. Its transport refuses GET
// and HEAD, so the WRITE token is never spent on reads: previews go through
// a Reader. Write operations are added with the write tools.
type Writer struct {
	c *upstream.Client
}

// NewWriter returns a writer, or ErrWritesDisabled.
func NewWriter(cfg *config.Config, o Options) (*Writer, error) {
	if !cfg.WriteEnabled || !cfg.WriteToken.IsSet() {
		return nil, ErrWritesDisabled
	}
	c, err := o.client(cfg.WriteToken, upstream.UnsafeMethodsOnly)
	if err != nil {
		return nil, err
	}
	return &Writer{c: c}, nil
}

// Health reports the last known state of the Management API write path.
func (w *Writer) Health() upstream.HealthSnapshot { return w.c.Health().Snapshot() }

// sendForm sends a form-encoded mutation, the Management API's default.
// Arrays use the name[] convention.
func (w *Writer) sendForm(ctx context.Context, method, op, path string, form url.Values) error {
	return w.send(ctx, upstream.Request{
		Method: method, Op: op, Path: path,
		Body: []byte(form.Encode()), ContentType: "application/x-www-form-urlencoded",
	})
}

// sendJSON sends a JSON mutation, for the operations that take one.
func (w *Writer) sendJSON(ctx context.Context, method, op, path string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return w.send(ctx, upstream.Request{Method: method, Op: op, Path: path, Body: b, ContentType: "application/json"})
}

func (w *Writer) send(ctx context.Context, r upstream.Request) error {
	resp, err := w.c.Do(ctx, r)
	if err != nil {
		return err
	}
	return w.c.DecodeEnvelope(r, resp.Body, nil)
}

// Destructive performs irreversible operations. It exists only when both
// writes and CONTROLD_ENABLE_DESTRUCTIVE are enabled.
type Destructive struct {
	w *Writer
}

// NewDestructive returns the destructive operations, or an error.
func NewDestructive(cfg *config.Config, w *Writer) (*Destructive, error) {
	if w == nil {
		return nil, ErrWritesDisabled
	}
	if !cfg.DestructiveEnabled {
		return nil, ErrDestructiveDisabled
	}
	return &Destructive{w: w}, nil
}

func (d *Destructive) delete(ctx context.Context, op, path string, form url.Values) error {
	return d.w.sendForm(ctx, http.MethodDelete, op, path, form)
}

// VerifyToken checks at startup that a token authenticates, with one
// GET /users. It is the only read ever made with the WRITE token, and it
// proves authentication, not write permission.
func VerifyToken(ctx context.Context, token config.Secret, o Options) error {
	c, err := o.client(token, upstream.SafeMethodsOnly)
	if err != nil {
		return err
	}
	return c.GetJSON(ctx, "GET /users", "/users", nil, nil)
}
