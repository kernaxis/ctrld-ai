package tools

import (
	"context"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// EndpointItem is an item of list_endpoints.
type EndpointItem struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Type           string     `json:"type,omitempty" jsonschema:"endpoint type (icon key)"`
	Enabled        bool       `json:"enabled"`
	Profile        *Ref       `json:"profile,omitempty" jsonschema:"enforced profile"`
	SecondProfile  *Ref       `json:"second_profile,omitempty" jsonschema:"second enforced profile, consulted after the first"`
	AnalyticsLevel int        `json:"analytics_level" jsonschema:"0 none, 1 some, 2 full"`
	ParentEndpoint string     `json:"parent_endpoint,omitempty" jsonschema:"ID of the parent endpoint, for client endpoints"`
	Clients        int        `json:"clients"`
	Created        *time.Time `json:"created,omitempty"`
}

// ListEndpointsRequest filters list_endpoints.
type ListEndpointsRequest struct {
	Search  string `json:"search,omitempty" jsonschema:"case-insensitive substring of the endpoint name or ID"`
	Profile string `json:"profile,omitempty" jsonschema:"only endpoints enforcing this profile (ID or name)"`
	PageRequest
}

// ListEndpoints lists endpoints.
func (s *Service) ListEndpoints(ctx context.Context, r ListEndpointsRequest) (Page[EndpointItem], error) {
	var profileID string
	if r.Profile != "" {
		p, err := s.resolveProfile(ctx, r.Profile)
		if err != nil {
			return Page[EndpointItem]{}, err
		}
		profileID = p.PK
	}
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return Page[EndpointItem]{}, err
	}
	out := []EndpointItem{}
	for _, d := range devices {
		if profileID != "" && !enforces(d, profileID) {
			continue
		}
		if contains(d.Name, r.Search) || contains(d.PK, r.Search) {
			out = append(out, endpointItem(d))
		}
	}
	return paginate(out, r.PageRequest)
}

func enforces(d management.Device, profileID string) bool {
	return (d.Profile != nil && d.Profile.PK == profileID) || (d.Profile2 != nil && d.Profile2.PK == profileID)
}

func endpointItem(d management.Device) EndpointItem {
	it := EndpointItem{
		ID:             d.PK,
		Name:           d.Name,
		Type:           d.Icon,
		Enabled:        d.Status == 1,
		AnalyticsLevel: int(d.Stats),
		Clients:        int(d.ClientCount),
		Created:        unixTime(int64(d.Created)),
	}
	if d.Profile != nil && d.Profile.PK != "" {
		it.Profile = &Ref{ID: d.Profile.PK, Name: d.Profile.Name}
	}
	if d.Profile2 != nil && d.Profile2.PK != "" {
		it.SecondProfile = &Ref{ID: d.Profile2.PK, Name: d.Profile2.Name}
	}
	if d.ParentDevice != nil {
		it.ParentEndpoint = d.ParentDevice.DeviceID
	}
	return it
}

// EndpointRequest names one endpoint.
type EndpointRequest struct {
	Endpoint string `json:"endpoint" jsonschema:"endpoint ID or exact name (case-insensitive)"`
}

// EndpointDetail is the result of get_endpoint.
type EndpointDetail struct {
	EndpointItem
	Resolvers Resolvers `json:"resolvers"`
	LearnIP   bool      `json:"learn_ip" jsonschema:"source addresses are learned and authorized automatically"`
	KnownIPs  []KnownIP `json:"known_ips" jsonschema:"latest source addresses seen (at most 50)"`
}

// Resolvers are the endpoint's DNS addresses.
type Resolvers struct {
	DoH  string   `json:"doh,omitempty"`
	DoT  string   `json:"dot,omitempty"`
	IPv4 []string `json:"ipv4,omitempty"`
	IPv6 []string `json:"ipv6,omitempty"`
}

// KnownIP is a source address seen for an endpoint.
type KnownIP struct {
	IP       string     `json:"ip"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	Country  string     `json:"country,omitempty"`
	City     string     `json:"city,omitempty"`
	ISP      string     `json:"isp,omitempty"`
	ASN      int        `json:"asn,omitempty"`
}

// GetEndpoint returns one endpoint with its resolvers and known addresses.
func (s *Service) GetEndpoint(ctx context.Context, r EndpointRequest) (EndpointDetail, error) {
	d, err := s.resolveEndpoint(ctx, r.Endpoint)
	if err != nil {
		return EndpointDetail{}, err
	}
	ips, err := s.m.KnownIPs(ctx, d.PK)
	if err != nil {
		return EndpointDetail{}, err
	}
	out := EndpointDetail{
		EndpointItem: endpointItem(d),
		Resolvers:    Resolvers{DoH: d.Resolvers.DoH, DoT: d.Resolvers.DoT, IPv4: d.Resolvers.V4, IPv6: d.Resolvers.V6},
		LearnIP:      d.LearnIP == 1,
		KnownIPs:     []KnownIP{},
	}
	for _, ip := range ips {
		out.KnownIPs = append(out.KnownIPs, KnownIP{
			IP: ip.IP, LastSeen: unixTime(int64(ip.TS)), Country: ip.Country, City: ip.City, ISP: ip.ISP, ASN: int(ip.ASN),
		})
	}
	return out, nil
}
