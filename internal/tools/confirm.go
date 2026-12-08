package tools

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrConfirmation is returned when a destructive call carries a
// confirmation token that does not authorize it.
var ErrConfirmation = errors.New("confirmation refused")

// confirmationTTL bounds the time between a preview and its confirmation.
const confirmationTTL = 5 * time.Minute

// confirmer issues and checks the tokens of the two-step destructive tools.
//
// A token is an HMAC over the tool, its resolved arguments, a fingerprint
// of the previewed state and an expiry. Confirming recomputes the preview:
// a token is refused if anything it covers changed in between. The key is
// random per process, so a restart invalidates every outstanding token and
// several replicas do not accept each other's tokens.
//
// The token goes back to the same model that asked for the preview. It
// prevents a one-shot destructive call and gives MCP clients a preview to
// show; it is not a human approval (see docs/security.md).
type confirmer struct {
	key [32]byte
	ttl time.Duration
	now func() time.Time
}

func newConfirmer(now func() time.Time) *confirmer {
	c := &confirmer{ttl: confirmationTTL, now: now}
	_, _ = rand.Read(c.key[:]) // never fails since Go 1.24
	return c
}

const tokenVersion = "v1"

// issue returns a token for tool, args and the previewed state.
func (c *confirmer) issue(tool string, args, fingerprint any) (string, time.Time, error) {
	exp := c.now().Add(c.ttl).Truncate(time.Second)
	mac, err := c.mac(tool, args, fingerprint, exp)
	if err != nil {
		return "", time.Time{}, err
	}
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(exp.Unix())) //nolint:gosec // G115: a current Unix time is positive
	enc := base64.RawURLEncoding
	return tokenVersion + "." + enc.EncodeToString(ts[:]) + "." + enc.EncodeToString(mac), exp, nil
}

// check verifies that token authorizes tool on args with the state now
// previewed.
func (c *confirmer) check(token, tool string, args, fingerprint any) error {
	refused := func(why string) error {
		return errors.Join(ErrConfirmation, errors.New(why+"; call the tool again without confirmation_token for a new preview"))
	}
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] != tokenVersion {
		return refused("malformed confirmation_token")
	}
	enc := base64.RawURLEncoding
	ts, err1 := enc.DecodeString(parts[1])
	got, err2 := enc.DecodeString(parts[2])
	if err1 != nil || err2 != nil || len(ts) != 8 {
		return refused("malformed confirmation_token")
	}
	exp := time.Unix(int64(binary.BigEndian.Uint64(ts)), 0) //nolint:gosec // G115: checked by the MAC below
	want, err := c.mac(tool, args, fingerprint, exp)
	if err != nil {
		return err
	}
	if !hmac.Equal(got, want) {
		return refused("the confirmation_token does not match: the arguments or the previewed state changed, or the server restarted")
	}
	if !c.now().Before(exp) {
		return refused("the confirmation_token expired")
	}
	return nil
}

func (c *confirmer) mac(tool string, args, fingerprint any, exp time.Time) ([]byte, error) {
	a, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	f, err := json.Marshal(fingerprint)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, c.key[:])
	for _, part := range [][]byte{[]byte(tokenVersion), []byte(tool), a, f, []byte(exp.UTC().Format(time.RFC3339))} {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(part)))
		m.Write(n[:])
		m.Write(part)
	}
	return m.Sum(nil), nil
}
