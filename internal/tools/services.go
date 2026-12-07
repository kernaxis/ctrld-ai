package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// ServiceItem is a service with the action a profile applies, if any.
type ServiceItem struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Action   *Action `json:"action,omitempty" jsonschema:"the profile's rule for this service; absent when it has none"`
	Warning  string  `json:"warning,omitempty"`
}

// ListProfileServicesRequest filters list_profile_services.
type ListProfileServicesRequest struct {
	ProfileRequest
	Search   string `json:"search,omitempty" jsonschema:"case-insensitive substring of the service ID or name"`
	Category string `json:"category,omitempty" jsonschema:"category ID from list_service_categories"`
	PageRequest
}

// ListProfileServices lists the services a profile has a rule for.
func (s *Service) ListProfileServices(ctx context.Context, r ListProfileServicesRequest) (Page[ServiceItem], error) {
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return Page[ServiceItem]{}, err
	}
	svcs, err := s.m.ProfileServices(ctx, p.PK)
	if err != nil {
		return Page[ServiceItem]{}, err
	}
	out := []ServiceItem{}
	for _, sv := range svcs {
		if matchService(sv, r.Search, r.Category) {
			out = append(out, serviceItem(sv, sv.Action))
		}
	}
	return paginate(out, r.PageRequest)
}

// SearchServicesRequest filters search_services.
type SearchServicesRequest struct {
	Query    string `json:"query,omitempty" jsonschema:"case-insensitive substring of the service ID or name"`
	Category string `json:"category,omitempty" jsonschema:"category ID from list_service_categories"`
	Profile  string `json:"profile,omitempty" jsonschema:"profile ID or name; when set, each service shows that profile's rule"`
	PageRequest
}

// SearchServices searches the service catalog.
func (s *Service) SearchServices(ctx context.Context, r SearchServicesRequest) (Page[ServiceItem], error) {
	if strings.TrimSpace(r.Query) == "" && strings.TrimSpace(r.Category) == "" {
		return Page[ServiceItem]{}, fmt.Errorf("%w: give a query or a category; the catalog has about a thousand services", ErrInvalidArgument)
	}
	catalog, err := s.services.get(ctx)
	if err != nil {
		return Page[ServiceItem]{}, err
	}
	rules := map[string]*management.Action{}
	if strings.TrimSpace(r.Profile) != "" {
		p, err := s.resolveProfile(ctx, r.Profile)
		if err != nil {
			return Page[ServiceItem]{}, err
		}
		svcs, err := s.m.ProfileServices(ctx, p.PK)
		if err != nil {
			return Page[ServiceItem]{}, err
		}
		for _, sv := range svcs {
			rules[string(sv.PK)] = sv.Action
		}
	}
	out := []ServiceItem{}
	for _, sv := range catalog {
		if matchService(sv, r.Query, r.Category) {
			out = append(out, serviceItem(sv, rules[string(sv.PK)]))
		}
	}
	return paginate(out, r.PageRequest)
}

func matchService(sv management.Service, search, category string) bool {
	if category != "" && !strings.EqualFold(sv.Category, category) {
		return false
	}
	return contains(string(sv.PK), search) || contains(string(sv.Name), search)
}

func serviceItem(sv management.Service, a *management.Action) ServiceItem {
	it := ServiceItem{ID: string(sv.PK), Name: string(sv.Name), Category: sv.Category, Warning: sv.Warning}
	if a != nil {
		v := actionOf(*a)
		it.Action = &v
	}
	return it
}

// Category is a service category.
type Category struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Services    int    `json:"services"`
	Description string `json:"description,omitempty"`
}

// ListCategoriesResult lists every category; the list is short.
type ListCategoriesResult struct {
	Categories []Category `json:"categories"`
}

// ListServiceCategories lists the service categories.
func (s *Service) ListServiceCategories(ctx context.Context) (ListCategoriesResult, error) {
	cats, err := s.categories.get(ctx)
	if err != nil {
		return ListCategoriesResult{}, err
	}
	out := ListCategoriesResult{Categories: []Category{}}
	for _, c := range cats {
		out.Categories = append(out.Categories, Category{ID: c.PK, Name: c.Name, Services: int(c.Count), Description: c.Description})
	}
	return out, nil
}

// ProxyItem is a redirect location.
type ProxyItem struct {
	ID          string `json:"id" jsonschema:"value to use as a redirect target"`
	City        string `json:"city"`
	Country     string `json:"country"`
	CountryName string `json:"country_name"`
}

// ListProxiesRequest filters list_proxies.
type ListProxiesRequest struct {
	Search string `json:"search,omitempty" jsonschema:"case-insensitive substring of the ID, city or country"`
	PageRequest
}

// ListProxies lists redirect locations.
func (s *Service) ListProxies(ctx context.Context, r ListProxiesRequest) (Page[ProxyItem], error) {
	proxies, err := s.proxies.get(ctx)
	if err != nil {
		return Page[ProxyItem]{}, err
	}
	out := []ProxyItem{}
	for _, p := range proxies {
		if contains(p.PK, r.Search) || contains(p.City, r.Search) || contains(p.Country, r.Search) || contains(p.CountryName, r.Search) {
			out = append(out, ProxyItem{ID: p.PK, City: p.City, Country: p.Country, CountryName: p.CountryName})
		}
	}
	return paginate(out, r.PageRequest)
}
