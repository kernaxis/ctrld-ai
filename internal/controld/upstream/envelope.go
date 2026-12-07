package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// envelope is the Control D response wrapper shared by Management and
// Analytics. Body stays raw: its shape depends on the operation.
type envelope struct {
	Success *FlexBool       `json:"success"`
	Body    json.RawMessage `json:"body"`
	Message string          `json:"message"`
	Error   *struct {
		Message string  `json:"message"`
		Code    FlexInt `json:"code"`
	} `json:"error"`
}

// GetJSON performs a GET and decodes the envelope's body into out.
func (c *Client) GetJSON(ctx context.Context, op, path string, query url.Values, out any) error {
	r := Request{Method: "GET", Op: op, Path: path, Query: query}
	resp, err := c.Do(ctx, r)
	if err != nil {
		return err
	}
	return c.DecodeEnvelope(r, resp.Body, out)
}

// DecodeEnvelope checks success and decodes body into out. A 2xx response
// whose envelope says success=false is an error.
func (c *Client) DecodeEnvelope(r Request, data []byte, out any) error {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return c.invalid(r, fmt.Errorf("decode envelope: %w", err))
	}
	if env.Success == nil || !bool(*env.Success) {
		e := c.newError(r, 200, ErrBadRequest, nil)
		if env.Error != nil {
			e.Code = int(env.Error.Code)
			e.Message = sanitizeMessage(env.Error.Message)
		}
		if env.Success == nil {
			e.Kind, e.Message = ErrInvalidResponse, "missing success flag"
		}
		c.health.record(e.Kind, c.now())
		return e
	}
	if out == nil {
		return nil
	}
	if len(env.Body) == 0 || bytes.Equal(env.Body, []byte("null")) {
		return c.invalid(r, fmt.Errorf("missing body"))
	}
	if err := json.Unmarshal(env.Body, out); err != nil {
		return c.invalid(r, fmt.Errorf("decode body: %w", err))
	}
	return nil
}

// DecodeJSON decodes a non-enveloped response body.
func (c *Client) DecodeJSON(r Request, data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return c.invalid(r, err)
	}
	return nil
}

func (c *Client) invalid(r Request, err error) error {
	c.health.record(ErrInvalidResponse, c.now())
	return c.newError(r, 200, ErrInvalidResponse, err)
}

// PathOf joins escaped path segments: PathOf("profiles", id, "rules").
func PathOf(segments ...string) string {
	var b strings.Builder
	for _, s := range segments {
		b.WriteByte('/')
		b.WriteString(url.PathEscape(s))
	}
	return b.String()
}

// FlexInt decodes a JSON number, a numeric string or a boolean. Control D
// mixes these for the same fields (verdictAction is "0"/"1").
type FlexInt int64

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	switch s {
	case "null", `""`:
		*f = 0
		return nil
	case "true":
		*f = 1
		return nil
	case "false":
		*f = 0
		return nil
	}
	if unq, err := strconv.Unquote(s); err == nil {
		s = strings.TrimSpace(unq)
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = FlexInt(n)
		return nil
	}
	if x, err := strconv.ParseFloat(s, 64); err == nil && x == float64(int64(x)) {
		*f = FlexInt(int64(x))
		return nil
	}
	return fmt.Errorf("FlexInt: cannot decode %s", b)
}

// FlexBool decodes true/false, 0/1 and their string forms.
type FlexBool bool

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexBool) UnmarshalJSON(b []byte) error {
	var n FlexInt
	if err := n.UnmarshalJSON(b); err != nil {
		return fmt.Errorf("FlexBool: cannot decode %s", b)
	}
	*f = n != 0
	return nil
}

// FlexString decodes a JSON string, or a number kept in its literal form.
// The service catalog has entries whose ID and name are numbers (a service
// named after a number).
type FlexString string

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	switch {
	case s == "null":
		*f = ""
	case strings.HasPrefix(s, `"`):
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexString(v)
	case json.Valid(b) && (s[0] == '-' || s[0] >= '0' && s[0] <= '9'):
		*f = FlexString(s)
	default:
		return fmt.Errorf("FlexString: cannot decode %s", b)
	}
	return nil
}
