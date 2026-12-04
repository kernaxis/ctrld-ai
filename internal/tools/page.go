package tools

import "fmt"

// Page limits.
const (
	DefaultLimit = 100
	MaxLimit     = 500
)

// PageRequest selects a window of a list.
type PageRequest struct {
	Offset int `json:"offset,omitempty" jsonschema:"number of matching items to skip (default 0)"`
	Limit  int `json:"limit,omitempty" jsonschema:"maximum number of items to return (default 100, at most 500)"`
}

// Page is the envelope of every list result.
type Page[T any] struct {
	Items      []T  `json:"items"`
	Total      int  `json:"total" jsonschema:"number of items matching the filters"`
	Returned   int  `json:"returned" jsonschema:"number of items in this page"`
	Offset     int  `json:"offset" jsonschema:"offset of the first item of this page"`
	Truncated  bool `json:"truncated" jsonschema:"true when more matching items follow this page"`
	NextOffset *int `json:"next_offset,omitempty" jsonschema:"offset to request for the next page, when truncated"`
}

// paginate cuts items according to r. Control D returns whole lists, so
// paging happens here.
func paginate[T any](items []T, r PageRequest) (Page[T], error) {
	if r.Offset < 0 {
		return Page[T]{}, fmt.Errorf("%w: offset must not be negative", ErrInvalidArgument)
	}
	if r.Limit < 0 || r.Limit > MaxLimit {
		return Page[T]{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidArgument, MaxLimit)
	}
	limit := r.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	p := Page[T]{Items: []T{}, Total: len(items), Offset: r.Offset}
	if r.Offset < len(items) {
		end := min(r.Offset+limit, len(items))
		p.Items = items[r.Offset:end]
		if end < len(items) {
			p.Truncated = true
			p.NextOffset = &end
		}
	}
	p.Returned = len(p.Items)
	return p, nil
}
