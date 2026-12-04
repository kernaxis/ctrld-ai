package tools

import "context"

// Account is the non-personal part of the account behind the READ token.
// Email, billing and security settings are deliberately not exposed.
type Account struct {
	Type            string `json:"type" jsonschema:"personal or organization"`
	AnalyticsRegion string `json:"analytics_region,omitempty" jsonschema:"region storing DNS analytics (stats_endpoint)"`
	Organization    *Org   `json:"organization,omitempty"`
}

// Org identifies the organization of an Organization account.
type Org struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Account returns the account summary.
func (s *Service) Account(ctx context.Context) (Account, error) {
	u, err := s.m.User(ctx)
	if err != nil {
		return Account{}, err
	}
	a := Account{Type: "personal", AnalyticsRegion: u.StatsEndpoint}
	if u.Org != nil && u.Org.PK != "" {
		a.Type = "organization"
		a.Organization = &Org{ID: u.Org.PK, Name: u.Org.Name}
		if u.Org.StatsEndpoint != "" {
			a.AnalyticsRegion = u.Org.StatsEndpoint
		}
	}
	return a, nil
}
