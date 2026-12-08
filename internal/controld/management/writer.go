package management

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// ErrWritesDisabled is returned when a Writer is requested without an active
// WRITE token.
var ErrWritesDisabled = errors.New("management: writes are disabled (no CONTROLD_API_TOKEN_WRITE, or CONTROLD_DISABLE_WRITE=true)")

// ErrDestructiveDisabled is returned when destructive operations are
// requested without CONTROLD_ENABLE_DESTRUCTIVE.
var ErrDestructiveDisabled = errors.New("management: destructive operations are disabled (CONTROLD_ENABLE_DESTRUCTIVE is not set)")

// ErrUnidentifiedResult is returned when Control D accepted a creation but
// its response does not say what it created. The creation happened: callers
// must report it as applied and must not repeat it.
var ErrUnidentifiedResult = errors.New("management: the creation was accepted but the response does not identify what was created")

// Writer performs mutations with the WRITE token. Its transport refuses GET
// and HEAD, so the WRITE token is never spent on reads: previews and
// read-backs go through a Reader. Writes are never retried (see upstream.Do).
//
// Bodies are form-encoded, the documented default, except where a JSON body
// was observed to be required. Field names follow the reference and the
// community clients cited in docs/controld-api/management.md.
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

// sendForm sends a form-encoded mutation, the Management API's default, and
// decodes the response body into out unless it is nil. Arrays use the
// name[] convention.
func (w *Writer) sendForm(ctx context.Context, method, op, path string, form url.Values, out any) error {
	r := upstream.Request{Method: method, Op: op, Path: path}
	if form != nil {
		r.Body, r.ContentType = []byte(form.Encode()), "application/x-www-form-urlencoded"
	}
	return w.send(ctx, r, out)
}

// sendJSON sends a JSON mutation, for the operations that take one.
func (w *Writer) sendJSON(ctx context.Context, method, op, path string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return w.send(ctx, upstream.Request{Method: method, Op: op, Path: path, Body: b, ContentType: "application/json"}, nil)
}

func (w *Writer) send(ctx context.Context, r upstream.Request, out any) error {
	resp, err := w.c.Do(ctx, r)
	if err != nil {
		return err
	}
	// The envelope says whether the mutation was accepted; only then is the
	// body decoded, so a body that cannot be read is told apart from a
	// refusal.
	if err := w.c.DecodeEnvelope(r, resp.Body, nil); err != nil || out == nil {
		return err
	}
	if err := w.c.DecodeEnvelope(r, resp.Body, out); err != nil {
		return fmt.Errorf("%w: %w", ErrUnidentifiedResult, err)
	}
	return nil
}

// ActionWrite is a rule decision to write: Do is 0 block, 1 bypass, 2 spoof,
// 3 redirect. Via is the spoof address or the proxy location of a redirect,
// and must be empty otherwise.
type ActionWrite struct {
	Do      int
	Enabled bool
	Via     string
}

func (a ActionWrite) form(f url.Values) {
	f.Set("do", strconv.Itoa(a.Do))
	f.Set("status", status(a.Enabled))
	if a.Via != "" {
		f.Set("via", a.Via)
	}
}

func status(enabled bool) string {
	if enabled {
		return "1"
	}
	return "0"
}

// RuleWrite creates or restates custom rules. Folder 0 is the root.
type RuleWrite struct {
	Hostnames []string
	Action    ActionWrite
	Folder    int64
}

func (r RuleWrite) form() url.Values {
	f := url.Values{}
	for _, h := range r.Hostnames {
		f.Add("hostnames[]", h)
	}
	r.Action.form(f)
	f.Set("group", strconv.FormatInt(r.Folder, 10))
	return f
}

// CreateRules creates custom rules (POST /profiles/{id}/rules, observed).
func (w *Writer) CreateRules(ctx context.Context, profileID string, r RuleWrite) error {
	return w.sendForm(ctx, http.MethodPost, "POST /profiles/{id}/rules", upstream.PathOf("profiles", profileID, "rules"), r.form(), nil)
}

// UpdateRules restates existing custom rules (PUT /profiles/{id}/rules,
// documented). Every field is sent: the call replaces action, state and
// folder of the listed hostnames and leaves the others untouched.
func (w *Writer) UpdateRules(ctx context.Context, profileID string, r RuleWrite) error {
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}/rules", upstream.PathOf("profiles", profileID, "rules"), r.form(), nil)
}

// SetRuleEnabled changes only a rule's state, keeping its action
// (PUT /profiles/{id}/rules/{hostname} with a JSON status, observed).
// Restating the action of a redirect rule without its target is rejected,
// which is why a state change goes through this call.
func (w *Writer) SetRuleEnabled(ctx context.Context, profileID, hostname string, enabled bool) error {
	n := 0
	if enabled {
		n = 1
	}
	return w.sendJSON(ctx, http.MethodPut, "PUT /profiles/{id}/rules/{hostname}",
		upstream.PathOf("profiles", profileID, "rules", hostname), map[string]int{"status": n})
}

// CreateFolder creates a custom-rule folder and returns its ID
// (POST /profiles/{id}/groups, observed).
func (w *Writer) CreateFolder(ctx context.Context, profileID, name string, enabled bool) (int64, error) {
	f := url.Values{"name": {name}, "status": {status(enabled)}}
	var body struct {
		Groups []Group `json:"groups"`
	}
	if err := w.sendForm(ctx, http.MethodPost, "POST /profiles/{id}/groups", upstream.PathOf("profiles", profileID, "groups"), f, &body); err != nil {
		return 0, err
	}
	for _, g := range body.Groups {
		if g.Name == name {
			return int64(g.PK), nil
		}
	}
	if len(body.Groups) == 1 {
		return int64(body.Groups[0].PK), nil
	}
	return 0, fmt.Errorf("%w: POST /profiles/{id}/groups", ErrUnidentifiedResult)
}

// UpdateFolder renames a folder or changes its state
// (PUT /profiles/{id}/groups/{folder}, documented).
func (w *Writer) UpdateFolder(ctx context.Context, profileID string, folder int64, name string, enabled bool) error {
	f := url.Values{"name": {name}, "status": {status(enabled)}}
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}/groups/{folder}",
		upstream.PathOf("profiles", profileID, "groups", strconv.FormatInt(folder, 10)), f, nil)
}

// SetFilter enables or disables a filter, optionally at a level
// (PUT /profiles/{id}/filters/filter/{filter}, documented). Filters only
// block, so do is always 0.
func (w *Writer) SetFilter(ctx context.Context, profileID, filterID string, enabled bool, level string) error {
	f := url.Values{"status": {status(enabled)}, "do": {"0"}}
	if level != "" {
		f.Set("lvl", level)
	}
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}/filters/filter/{filter}",
		upstream.PathOf("profiles", profileID, "filters", "filter", filterID), f, nil)
}

// SetService sets a profile's rule for a service
// (PUT /profiles/{id}/services/{service}, documented).
func (w *Writer) SetService(ctx context.Context, profileID, serviceID string, a ActionWrite) error {
	f := url.Values{}
	a.form(f)
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}/services/{service}",
		upstream.PathOf("profiles", profileID, "services", serviceID), f, nil)
}

// SetDefaultRule sets a profile's default rule (PUT /profiles/{id}/default,
// documented). The default rule is always enabled.
func (w *Writer) SetDefaultRule(ctx context.Context, profileID string, a ActionWrite) error {
	a.Enabled = true
	f := url.Values{}
	a.form(f)
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}/default", upstream.PathOf("profiles", profileID, "default"), f, nil)
}

// SetOption sets a profile option (PUT /profiles/{id}/options/{name},
// documented): status 1 with a value sets it, status 0 turns it off.
func (w *Writer) SetOption(ctx context.Context, profileID, optionID string, enabled bool, value string) error {
	f := url.Values{"status": {status(enabled)}}
	if enabled && value != "" {
		f.Set("value", value)
	}
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}/options/{name}",
		upstream.PathOf("profiles", profileID, "options", optionID), f, nil)
}

// CreateProfile creates a profile, empty or as a copy of cloneFrom
// (POST /profiles; observed without clone, clone_profile_id documented).
func (w *Writer) CreateProfile(ctx context.Context, name, cloneFrom string) (*Profile, error) {
	f := url.Values{"name": {name}}
	if cloneFrom != "" {
		f.Set("clone_profile_id", cloneFrom)
	}
	var body struct {
		Profiles []Profile `json:"profiles"`
	}
	if err := w.sendForm(ctx, http.MethodPost, "POST /profiles", "/profiles", f, &body); err != nil {
		return nil, err
	}
	if len(body.Profiles) == 0 || body.Profiles[0].PK == "" {
		return nil, fmt.Errorf("%w: POST /profiles holds no profile", ErrUnidentifiedResult)
	}
	return &body.Profiles[0], nil
}

// RenameProfile renames a profile (PUT /profiles/{id}, documented).
func (w *Writer) RenameProfile(ctx context.Context, profileID, name string) error {
	return w.sendForm(ctx, http.MethodPut, "PUT /profiles/{id}", upstream.PathOf("profiles", profileID), url.Values{"name": {name}}, nil)
}

// DeviceWrite creates an endpoint. Stats is the analytics level (0 none,
// 1 some, 2 full); nil leaves the Control D default.
type DeviceWrite struct {
	Name      string
	ProfileID string
	Profile2  string
	Stats     *int
}

// CreateDevice creates an endpoint (POST /devices, observed). The response
// holds the device directly in body, without the documented wrapper.
func (w *Writer) CreateDevice(ctx context.Context, d DeviceWrite) (*Device, error) {
	f := url.Values{"name": {d.Name}, "profile_id": {d.ProfileID}}
	if d.Profile2 != "" {
		f.Set("profile_id2", d.Profile2)
	}
	if d.Stats != nil {
		f.Set("stats", strconv.Itoa(*d.Stats))
	}
	var dev Device
	if err := w.sendForm(ctx, http.MethodPost, "POST /devices", "/devices", f, &dev); err != nil {
		return nil, err
	}
	if dev.PK == "" {
		return nil, fmt.Errorf("%w: POST /devices holds no device ID", ErrUnidentifiedResult)
	}
	return &dev, nil
}

// DeviceUpdate changes an endpoint. Nil fields are left as they are; a
// Profile2 of "" removes the secondary profile.
type DeviceUpdate struct {
	Name      *string
	ProfileID *string
	Profile2  *string
	Stats     *int
}

// UpdateDevice changes an endpoint (PUT /devices/{id}, documented). The API
// answers 200 for fields it ignores: the write keys are profile_id and
// profile_id2, not the profile and profile2 of reads.
func (w *Writer) UpdateDevice(ctx context.Context, deviceID string, d DeviceUpdate) error {
	f := url.Values{}
	if d.Name != nil {
		f.Set("name", *d.Name)
	}
	if d.ProfileID != nil {
		f.Set("profile_id", *d.ProfileID)
	}
	if d.Profile2 != nil {
		p2 := *d.Profile2
		if p2 == "" {
			p2 = "-1" // the API's sentinel for "no secondary profile"
		}
		f.Set("profile_id2", p2)
	}
	if d.Stats != nil {
		f.Set("stats", strconv.Itoa(*d.Stats))
	}
	if len(f) == 0 {
		return errors.New("management: UpdateDevice: nothing to change")
	}
	return w.sendForm(ctx, http.MethodPut, "PUT /devices/{id}", upstream.PathOf("devices", deviceID), f, nil)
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

func (d *Destructive) delete(ctx context.Context, op, path string) error {
	return d.w.sendForm(ctx, http.MethodDelete, op, path, nil, nil)
}

// DeleteRule deletes one custom rule (observed without a body).
func (d *Destructive) DeleteRule(ctx context.Context, profileID, hostname string) error {
	return d.delete(ctx, "DELETE /profiles/{id}/rules/{hostname}", upstream.PathOf("profiles", profileID, "rules", hostname))
}

// DeleteFolder deletes a folder and every rule in it (observed without the
// body the reference marks as required).
func (d *Destructive) DeleteFolder(ctx context.Context, profileID string, folder int64) error {
	return d.delete(ctx, "DELETE /profiles/{id}/groups/{folder}", upstream.PathOf("profiles", profileID, "groups", strconv.FormatInt(folder, 10)))
}

// DeleteProfile deletes a profile; Control D refuses while an endpoint
// enforces it.
func (d *Destructive) DeleteProfile(ctx context.Context, profileID string) error {
	return d.delete(ctx, "DELETE /profiles/{id}", upstream.PathOf("profiles", profileID))
}

// DeleteDevice deletes an endpoint, which stops DNS resolution for every
// device using its resolvers (observed without a body).
func (d *Destructive) DeleteDevice(ctx context.Context, deviceID string) error {
	return d.delete(ctx, "DELETE /devices/{id}", upstream.PathOf("devices", deviceID))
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
