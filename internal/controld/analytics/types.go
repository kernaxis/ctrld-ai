package analytics

import (
	"encoding/json"

	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Fields follow observed responses (docs/controld-api/analytics.md), which
// differ from the specification in places.

type flexInt = upstream.FlexInt

// DataAvailability is GET /v2/data-availability as observed.
type DataAvailability struct {
	QueryCutoffDate string      `json:"queryCutoffDate"`
	Retentions      []Retention `json:"retentions"`
}

// Retention is the retention of one data scope (raw_queries, agg_queries).
type Retention struct {
	DataScope     string  `json:"dataScope"`
	RetentionDays flexInt `json:"retentionDays"`
}

// Query is one activity-log record. It holds personal data (source IPs,
// client names, GeoIP): never log it.
type Query struct {
	Timestamp    string     `json:"timestamp"`
	Question     string     `json:"question"`
	RRType       string     `json:"rrType"`
	Action       flexInt    `json:"action"`
	Trigger      string     `json:"trigger,omitempty"`
	TriggerValue string     `json:"triggerValue,omitempty"`
	Protocol     string     `json:"protocol"`
	StatusCode   flexInt    `json:"statusCode"`
	EndpointID   string     `json:"endpointId"`
	EndpointName string     `json:"endpointName,omitempty"`
	ClientID     string     `json:"clientId,omitempty"`
	ProfileID    string     `json:"profileId,omitempty"`
	SourceIP     string     `json:"sourceIp"`
	SourceGeoIP  GeoIP      `json:"sourceGeoip"`
	Answers      []Answer   `json:"answers,omitempty"`
	Categories   []Category `json:"categories,omitempty"`
	Services     []string   `json:"services,omitempty"`
}

// GeoIP locates an address.
type GeoIP struct {
	CountryCode string  `json:"countryCode,omitempty"`
	City        string  `json:"city,omitempty"`
	ISP         string  `json:"isp,omitempty"`
	ASN         flexInt `json:"asn,omitempty"`
}

// Answer is a resolved answer of a query.
type Answer struct {
	IPs   []string `json:"ips"`
	GeoIP GeoIP    `json:"geoip"`
}

// Category is a content category assigned to a query.
type Category struct {
	ID         flexInt `json:"categoryId"`
	Name       string  `json:"categoryName"`
	Confidence float64 `json:"confidence"`
}

// ActivityPage is one page of the activity log. There is no total: a full
// page means more results may exist.
type ActivityPage struct {
	Queries     []Query `json:"queries"`
	Page        int     `json:"page"`
	PageSize    int     `json:"pageSize"`
	MayHaveMore bool    `json:"mayHaveMore"`
}

// Count is an ungrouped statistic.
type Count struct {
	Count     flexInt `json:"count"`
	StartTime string  `json:"startTime"`
	EndTime   string  `json:"endTime"`
}

// GroupCounts is a statistic grouped by a dimension, top groups first.
type GroupCounts struct {
	Counts    []GroupCount `json:"counts"`
	StartTime string       `json:"startTime"`
	EndTime   string       `json:"endTime"`
}

// GroupCount is one group of GroupCounts.
type GroupCount struct {
	Value string  `json:"value"`
	Count flexInt `json:"count"`
}

// Timeseries is an ungrouped time series.
type Timeseries struct {
	Points    []Point `json:"queries"`
	StartTime string  `json:"startTime"`
	EndTime   string  `json:"endTime"`
}

// Point is one step of a time series.
type Point struct {
	Time  string  `json:"time"`
	Count flexInt `json:"count"`
}

// GroupedTimeseries is a time series with one count per group value.
type GroupedTimeseries struct {
	Points    []GroupedPoint `json:"queries"`
	StartTime string         `json:"startTime"`
	EndTime   string         `json:"endTime"`
}

// GroupedPoint is one step of a grouped time series.
type GroupedPoint struct {
	Time   string             `json:"time"`
	Counts map[string]flexInt `json:"count"`
}

// Trend compares a window with its baseline, per group.
type Trend struct {
	Groups            []TrendGroup `json:"groups"`
	StartTime         string       `json:"startTime"`
	EndTime           string       `json:"endTime"`
	BaselineStartTime string       `json:"baselineStartTime"`
	BaselineEndTime   string       `json:"baselineEndTime"`
}

// TrendGroup is one group of a Trend.
type TrendGroup struct {
	Group    string  `json:"group"`
	Current  flexInt `json:"current"`
	Baseline flexInt `json:"baseline"`
}

// EndpointClients is the client metadata of one endpoint (GET /v2/client).
// Client IDs can be human-readable device names: personal data.
type EndpointClients struct {
	LastActivityTime string                     `json:"lastActivityTime"`
	Clients          map[string]json.RawMessage `json:"clients"`
}
