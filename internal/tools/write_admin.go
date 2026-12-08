package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// ProfileState is a profile as written and read back.
type ProfileState struct {
	ID   string `json:"id,omitempty" jsonschema:"assigned by Control D on creation"`
	Name string `json:"name"`
}

func sameProfile(a, b ProfileState) bool {
	return (a.ID == "" || a.ID == b.ID) && a.Name == b.Name
}

// checkProfileName refuses a name another profile already has: tools
// resolve profiles by name and would then report an ambiguity.
func (s *Service) checkProfileName(ctx context.Context, name, except string) error {
	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return err
	}
	for _, p := range profiles {
		if p.PK != except && strings.EqualFold(p.Name, name) {
			return fmt.Errorf("%w: profile %q already exists (ID %s)", ErrInvalidArgument, p.Name, p.PK)
		}
	}
	return nil
}

func (s *Service) readProfile(ctx context.Context, id string) (*ProfileState, error) {
	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.PK == id {
			return &ProfileState{ID: p.PK, Name: p.Name}, nil
		}
	}
	return nil, nil
}

// findProfile looks a profile up by name, or returns nil.
func (s *Service) findProfile(ctx context.Context, name string) (*ProfileState, error) {
	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if strings.EqualFold(p.Name, name) {
			return &ProfileState{ID: p.PK, Name: p.Name}, nil
		}
	}
	return nil, nil
}

// CreateProfileRequest is the input of create_profile.
type CreateProfileRequest struct {
	Name      string `json:"name" jsonschema:"profile name, unique in the account"`
	CloneFrom string `json:"clone_from,omitempty" jsonschema:"profile ID or name to copy the configuration of; empty creates a blank profile"`
	DryRunRequest
}

// CreateProfile creates a blank profile or a copy of another.
func (s *Service) CreateProfile(ctx context.Context, r CreateProfileRequest) (WriteResult[ProfileState], error) {
	var res WriteResult[ProfileState]
	name, err := requireName("profile", r.Name)
	if err != nil {
		return res, err
	}
	var clone string
	if strings.TrimSpace(r.CloneFrom) != "" {
		src, err := s.resolveProfile(ctx, r.CloneFrom)
		if err != nil {
			return res, err
		}
		clone = src.PK
		res.Notes = append(res.Notes, fmt.Sprintf("copy of %s (%s); cloning is documented by Control D but was not observed by ctrld-ai, so check the new profile", src.Name, src.PK))
	}
	if err := s.checkProfileName(ctx, name, ""); err != nil {
		return res, err
	}
	expected := ProfileState{Name: name}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	created, err := s.w.CreateProfile(ctx, name, clone)
	var id string
	if created != nil {
		id = created.PK
	}
	s.audit(ctx, "create_profile", err, []slog.Attr{slog.String("profile", id), slog.String("clone_from", clone)}, slog.String("name", name))
	if errors.Is(err, management.ErrUnidentifiedResult) {
		found, rerr := s.findProfile(ctx, name)
		if found != nil {
			expected.ID = found.ID
		}
		unidentified(&res, expected, found, rerr, sameProfile)
		return res, nil
	}
	if err != nil {
		return res, err
	}
	expected.ID = id
	after, rerr := s.readProfile(ctx, id)
	settle(&res, expected, after, rerr, sameProfile)
	return res, nil
}

// UpdateProfileRequest is the input of update_profile.
type UpdateProfileRequest struct {
	ProfileRequest
	Name string `json:"name" jsonschema:"new profile name, unique in the account"`
	DryRunRequest
}

// UpdateProfile renames a profile.
func (s *Service) UpdateProfile(ctx context.Context, r UpdateProfileRequest) (WriteResult[ProfileState], error) {
	var res WriteResult[ProfileState]
	name, err := requireName("profile", r.Name)
	if err != nil {
		return res, err
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	before := ProfileState{ID: p.PK, Name: p.Name}
	res.Before = &before
	expected := ProfileState{ID: p.PK, Name: name}
	if before.Name == name {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if err := s.checkProfileName(ctx, name, p.PK); err != nil {
		return res, err
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.RenameProfile(ctx, p.PK, name)
	s.audit(ctx, "update_profile", err, []slog.Attr{slog.String("profile", p.PK)}, slog.String("name", name))
	if err != nil {
		return res, err
	}
	after, rerr := s.readProfile(ctx, p.PK)
	settle(&res, expected, after, rerr, sameProfile)
	return res, nil
}

// EndpointState is an endpoint as written and read back.
type EndpointState struct {
	ID             string `json:"id,omitempty" jsonschema:"assigned by Control D on creation"`
	Name           string `json:"name"`
	Profile        *Ref   `json:"profile,omitempty"`
	SecondProfile  *Ref   `json:"second_profile,omitempty"`
	AnalyticsLevel *int   `json:"analytics_level,omitempty" jsonschema:"0 none, 1 some, 2 full"`
	DoH            string `json:"doh,omitempty" jsonschema:"DNS-over-HTTPS resolver, after a creation"`
}

func endpointState(d management.Device) EndpointState {
	it := endpointItem(d)
	level := it.AnalyticsLevel
	return EndpointState{ID: it.ID, Name: it.Name, Profile: it.Profile, SecondProfile: it.SecondProfile, AnalyticsLevel: &level, DoH: d.Resolvers.DoH}
}

func sameRef(a, b *Ref) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.ID == b.ID
}

func sameEndpoint(a, b EndpointState) bool {
	return (a.ID == "" || a.ID == b.ID) && a.Name == b.Name && sameRef(a.Profile, b.Profile) &&
		sameRef(a.SecondProfile, b.SecondProfile) &&
		(a.AnalyticsLevel == nil || b.AnalyticsLevel != nil && *a.AnalyticsLevel == *b.AnalyticsLevel)
}

func (s *Service) readEndpoint(ctx context.Context, id string) (*EndpointState, error) {
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		if d.PK == id {
			st := endpointState(d)
			return &st, nil
		}
	}
	return nil, nil
}

// findEndpoint looks an endpoint up by name, or returns nil.
func (s *Service) findEndpoint(ctx context.Context, name string) (*EndpointState, error) {
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		if strings.EqualFold(d.Name, name) {
			st := endpointState(d)
			return &st, nil
		}
	}
	return nil, nil
}

// checkEndpointName refuses a name another endpoint already has, which
// Control D also refuses.
func (s *Service) checkEndpointName(ctx context.Context, name, except string) error {
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if d.PK != except && strings.EqualFold(d.Name, name) {
			return fmt.Errorf("%w: endpoint %q already exists (ID %s)", ErrInvalidArgument, d.Name, d.PK)
		}
	}
	return nil
}

func analyticsLevel(level *int) error {
	if level != nil && (*level < 0 || *level > 2) {
		return fmt.Errorf("%w: analytics_level must be 0 (none), 1 (some) or 2 (full)", ErrInvalidArgument)
	}
	return nil
}

// CreateEndpointRequest is the input of create_endpoint.
type CreateEndpointRequest struct {
	Name           string `json:"name" jsonschema:"endpoint name, unique in the account"`
	Profile        string `json:"profile" jsonschema:"profile ID or name the endpoint enforces"`
	SecondProfile  string `json:"second_profile,omitempty" jsonschema:"optional second profile ID or name, consulted after the first"`
	AnalyticsLevel *int   `json:"analytics_level,omitempty" jsonschema:"0 none, 1 some, 2 full (default: the Control D default)"`
	DryRunRequest
}

// CreateEndpoint creates an endpoint and returns its resolvers.
func (s *Service) CreateEndpoint(ctx context.Context, r CreateEndpointRequest) (WriteResult[EndpointState], error) {
	var res WriteResult[EndpointState]
	name, err := requireName("endpoint", r.Name)
	if err != nil {
		return res, err
	}
	if err := analyticsLevel(r.AnalyticsLevel); err != nil {
		return res, err
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	expected := EndpointState{Name: name, Profile: &Ref{ID: p.PK, Name: p.Name}, AnalyticsLevel: r.AnalyticsLevel}
	spec := management.DeviceWrite{Name: name, ProfileID: p.PK, Stats: r.AnalyticsLevel}
	if strings.TrimSpace(r.SecondProfile) != "" {
		p2, err := s.resolveProfile(ctx, r.SecondProfile)
		if err != nil {
			return res, err
		}
		if p2.PK == p.PK {
			return res, fmt.Errorf("%w: second_profile is the same as profile", ErrInvalidArgument)
		}
		spec.Profile2 = p2.PK
		expected.SecondProfile = &Ref{ID: p2.PK, Name: p2.Name}
	}
	if err := s.checkEndpointName(ctx, name, ""); err != nil {
		return res, err
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		res.Notes = append(res.Notes, "the endpoint ID and resolver addresses are assigned by Control D on creation")
		return res, nil
	}
	dev, err := s.w.CreateDevice(ctx, spec)
	var id string
	if dev != nil {
		id = dev.PK
	}
	s.audit(ctx, "create_endpoint", err, []slog.Attr{slog.String("endpoint", id), slog.String("profile", p.PK)}, slog.String("name", name))
	if errors.Is(err, management.ErrUnidentifiedResult) {
		found, rerr := s.findEndpoint(ctx, name)
		if found != nil {
			expected.ID = found.ID
		}
		unidentified(&res, expected, found, rerr, sameEndpoint)
		return res, nil
	}
	if err != nil {
		return res, err
	}
	expected.ID = id
	after, rerr := s.readEndpoint(ctx, id)
	settle(&res, expected, after, rerr, sameEndpoint)
	return res, nil
}

// UpdateEndpointRequest is the input of update_endpoint.
type UpdateEndpointRequest struct {
	EndpointRequest
	Name           string `json:"name,omitempty" jsonschema:"new name"`
	Profile        string `json:"profile,omitempty" jsonschema:"profile ID or name to enforce instead of the current one"`
	SecondProfile  string `json:"second_profile,omitempty" jsonschema:"second profile ID or name, or none to remove it"`
	AnalyticsLevel *int   `json:"analytics_level,omitempty" jsonschema:"0 none, 1 some, 2 full"`
	DryRunRequest
}

// UpdateEndpoint renames an endpoint or changes its profiles or analytics
// level. Omitted fields keep their current value.
func (s *Service) UpdateEndpoint(ctx context.Context, r UpdateEndpointRequest) (WriteResult[EndpointState], error) {
	var res WriteResult[EndpointState]
	if err := analyticsLevel(r.AnalyticsLevel); err != nil {
		return res, err
	}
	if strings.TrimSpace(r.Name) == "" && strings.TrimSpace(r.Profile) == "" && strings.TrimSpace(r.SecondProfile) == "" && r.AnalyticsLevel == nil {
		return res, fmt.Errorf("%w: give a name, a profile, a second_profile or an analytics_level", ErrInvalidArgument)
	}
	d, err := s.resolveEndpoint(ctx, r.Endpoint)
	if err != nil {
		return res, err
	}
	before := endpointState(d)
	before.DoH = ""
	res.Before = &before
	expected := before
	var upd management.DeviceUpdate
	if strings.TrimSpace(r.Name) != "" {
		if expected.Name, err = requireName("endpoint", r.Name); err != nil {
			return res, err
		}
		if err := s.checkEndpointName(ctx, expected.Name, d.PK); err != nil {
			return res, err
		}
		upd.Name = &expected.Name
	}
	if strings.TrimSpace(r.Profile) != "" {
		p, err := s.resolveProfile(ctx, r.Profile)
		if err != nil {
			return res, err
		}
		expected.Profile = &Ref{ID: p.PK, Name: p.Name}
		upd.ProfileID = &p.PK
	}
	switch p2 := strings.TrimSpace(r.SecondProfile); {
	case p2 == "":
	case strings.EqualFold(p2, "none"):
		expected.SecondProfile = nil
		upd.Profile2 = new("")
	default:
		p, err := s.resolveProfile(ctx, p2)
		if err != nil {
			return res, err
		}
		expected.SecondProfile = &Ref{ID: p.PK, Name: p.Name}
		upd.Profile2 = &p.PK
	}
	if expected.Profile != nil && expected.SecondProfile != nil && expected.Profile.ID == expected.SecondProfile.ID {
		return res, fmt.Errorf("%w: the second profile would be the same as the first", ErrInvalidArgument)
	}
	if r.AnalyticsLevel != nil {
		expected.AnalyticsLevel = r.AnalyticsLevel
		upd.Stats = r.AnalyticsLevel
	}
	if sameEndpoint(expected, before) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if !sameRef(expected.Profile, before.Profile) || !sameRef(expected.SecondProfile, before.SecondProfile) {
		res.Notes = append(res.Notes, "changing an endpoint's profiles changes DNS filtering for every device using it, immediately")
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.UpdateDevice(ctx, d.PK, upd)
	s.audit(ctx, "update_endpoint", err, []slog.Attr{slog.String("endpoint", d.PK)})
	if err != nil {
		return res, err
	}
	after, rerr := s.readEndpoint(ctx, d.PK)
	if after != nil {
		after.DoH = ""
	}
	settle(&res, expected, after, rerr, sameEndpoint)
	return res, nil
}
