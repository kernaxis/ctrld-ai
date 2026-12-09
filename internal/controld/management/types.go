package management

import (
	"encoding/json"

	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Fields follow observed responses (docs/controld-api/management.md).
// Unknown fields are ignored, and numeric fields accept numbers or strings.

type (
	flexInt    = upstream.FlexInt
	flexString = upstream.FlexString
)

// User is the account behind the token (GET /users). Only fields ctrld-ai
// uses are decoded; the response also carries personal data.
type User struct {
	PK            string   `json:"PK"`
	StatsEndpoint string   `json:"stats_endpoint"`
	Org           *UserOrg `json:"org,omitempty"`
}

// UserOrg is present for Organization accounts.
type UserOrg struct {
	PK            string `json:"PK"`
	Name          string `json:"name"`
	StatsEndpoint string `json:"stats_endpoint"`
}

// Action is a rule decision: Do is 0 block, 1 bypass, 2 spoof/redirect, 3
// redirect via proxy; Status is 1 enabled, 0 disabled.
type Action struct {
	Do     flexInt `json:"do"`
	Status flexInt `json:"status"`
	Via    string  `json:"via,omitempty"`
	Level  string  `json:"lvl,omitempty"`
}

// Profile is an item of GET /profiles.
type Profile struct {
	PK      string         `json:"PK"`
	Name    string         `json:"name"`
	Updated flexInt        `json:"updated"`
	Summary ProfileSummary `json:"profile"`
}

// ProfileSummary carries per-category counts and the default rule.
type ProfileSummary struct {
	Filters         Count          `json:"flt"`
	ExternalFilters Count          `json:"cflt"`
	IPFilters       Count          `json:"ipflt"`
	Rules           Count          `json:"rule"`
	Services        Count          `json:"svc"`
	Groups          Count          `json:"grp"`
	Options         ProfileOptions `json:"opt"`
	Default         Action         `json:"da"`
}

// ProfileOptions carries the options a profile sets. Options absent from
// Data are at their catalog default.
type ProfileOptions struct {
	Count flexInt       `json:"count"`
	Data  []OptionValue `json:"data"`
}

// OptionValue is an option set on a profile. Value is numeric (observed as a
// JSON number); its meaning depends on the option type in the catalog.
type OptionValue struct {
	PK    string      `json:"PK"`
	Value json.Number `json:"value"`
}

// Count wraps the {"count": n} objects of profile summaries.
type Count struct {
	Count flexInt `json:"count"`
}

// Filter is a native or external filter of a profile.
type Filter struct {
	PK          string        `json:"PK"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Additional  string        `json:"additional"`
	Status      flexInt       `json:"status"`
	Action      *Action       `json:"action,omitempty"`
	Levels      []FilterLevel `json:"levels,omitempty"`
}

// FilterLevel is a strength level of a filter.
type FilterLevel struct {
	Name   string  `json:"name"`
	Title  string  `json:"title"`
	Type   string  `json:"type"`
	Status flexInt `json:"status"`
}

// Service is a service of a profile or of the catalog. PK and Name are
// numbers for a few catalog entries.
type Service struct {
	PK             flexString `json:"PK"`
	Name           flexString `json:"name"`
	Category       string     `json:"category"`
	UnlockLocation string     `json:"unlock_location,omitempty"`
	Warning        string     `json:"warning,omitempty"`
	Action         *Action    `json:"action,omitempty"`
	Locations      []string   `json:"locations,omitempty"`
}

// ServiceCategory is an item of GET /services/categories.
type ServiceCategory struct {
	PK          string  `json:"PK"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Count       flexInt `json:"count"`
}

// Group is a custom-rule folder. Its PK is numeric.
type Group struct {
	PK     flexInt `json:"PK"`
	Name   string  `json:"group"`
	Action Action  `json:"action"`
	Count  flexInt `json:"count"`
}

// Rule is a custom rule. PK is the hostname or pattern; Group 0 is the root.
type Rule struct {
	PK     string  `json:"PK"`
	Order  flexInt `json:"order"`
	Group  flexInt `json:"group"`
	Action Action  `json:"action"`
	// Comment is the rule's free-text note, absent when none is set.
	Comment string `json:"comment"`
}

// Option is a profile option definition (GET /profiles/options).
type Option struct {
	PK           string          `json:"PK"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	Type         string          `json:"type"`
	InfoURL      string          `json:"info_url"`
	DefaultValue json.RawMessage `json:"default_value,omitempty"`
}

// Restriction is a profile restriction (or its catalog entry).
type Restriction struct {
	PK          string `json:"PK"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Device is an endpoint (GET /devices). PK equals Resolvers.UID.
type Device struct {
	PK           string        `json:"PK"`
	DeviceID     string        `json:"device_id"`
	Name         string        `json:"name"`
	Icon         string        `json:"icon"`
	Status       flexInt       `json:"status"`
	Stats        flexInt       `json:"stats"`
	LearnIP      flexInt       `json:"learn_ip"`
	ClientCount  flexInt       `json:"client_count"`
	IPCount      flexInt       `json:"ip_count"`
	Created      flexInt       `json:"ts"`
	Profile      *DeviceRef    `json:"profile,omitempty"`
	Profile2     *DeviceRef    `json:"profile2,omitempty"`
	Resolvers    Resolvers     `json:"resolvers"`
	ParentDevice *ParentDevice `json:"parent_device,omitempty"`
}

// DeviceRef is a profile reference on an endpoint.
type DeviceRef struct {
	PK      string  `json:"PK"`
	Name    string  `json:"name"`
	Updated flexInt `json:"updated"`
}

// Resolvers are an endpoint's DNS addresses.
type Resolvers struct {
	UID string   `json:"uid"`
	DoH string   `json:"doh"`
	DoT string   `json:"dot"`
	V4  []string `json:"v4,omitempty"`
	V6  []string `json:"v6,omitempty"`
}

// ParentDevice links a client endpoint to its parent.
type ParentDevice struct {
	DeviceID string `json:"device_id"`
	ClientID string `json:"client_id"`
}

// DeviceType is a family of endpoint icons (GET /devices/types).
type DeviceType struct {
	Name     string         `json:"name"`
	SetupURL string         `json:"setup_url,omitempty"`
	Icons    map[string]any `json:"icons"`
}

// KnownIP is a recently seen source address of an endpoint (GET /access).
// The item shape follows the reference: P0 only observed an empty list.
type KnownIP struct {
	IP      string  `json:"ip"`
	TS      flexInt `json:"ts"`
	Country string  `json:"country,omitempty"`
	City    string  `json:"city,omitempty"`
	ISP     string  `json:"isp,omitempty"`
	ASN     flexInt `json:"asn,omitempty"`
}

// Proxy is a redirect location (GET /proxies).
type Proxy struct {
	PK          string  `json:"PK"`
	UID         string  `json:"uid"`
	City        string  `json:"city"`
	Country     string  `json:"country"`
	CountryName string  `json:"country_name"`
	Lat         float64 `json:"gps_lat"`
	Long        float64 `json:"gps_long"`
}

// AnalyticsLevel is an endpoint analytics level (0 none, 1 some, 2 full).
type AnalyticsLevel struct {
	PK    flexInt `json:"PK"`
	Title string  `json:"title"`
}

// AnalyticsEndpoint is an Analytics storage region.
type AnalyticsEndpoint struct {
	PK          string `json:"PK"`
	Title       string `json:"title"`
	CountryCode string `json:"country_code"`
}

// IPInfo describes the caller's address as seen by Control D (GET /ip).
type IPInfo struct {
	IP      string  `json:"ip"`
	Type    string  `json:"type"`
	Org     string  `json:"org"`
	ASN     flexInt `json:"asn"`
	Country string  `json:"country"`
	POP     string  `json:"pop"`
	Handler string  `json:"handler"`
}
