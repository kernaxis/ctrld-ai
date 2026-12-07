package tools

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
)

// Retention of Control D analytics (observed, GET /v2/data-availability).
const (
	rawRetention = 33 * 24 * time.Hour
	aggRetention = 368 * 24 * time.Hour
	defaultLast  = 24 * time.Hour
)

// WindowRequest selects a time range: either last, or start and end.
type WindowRequest struct {
	Last  string `json:"last,omitempty" jsonschema:"duration ending now, such as 30m, 6h, 24h or 7d (default 24h)"`
	Start string `json:"start,omitempty" jsonschema:"start time, RFC 3339 (for example 2026-12-01T00:00:00Z); use instead of last"`
	End   string `json:"end,omitempty" jsonschema:"end time, RFC 3339; defaults to now"`
}

// WindowView echoes the resolved window.
type WindowView struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// resolve turns the request into a window no older than maxAge.
func (r WindowRequest) resolve(now time.Time, maxAge time.Duration) (analytics.Window, error) {
	now = now.UTC().Truncate(time.Second)
	if r.Last != "" && (r.Start != "" || r.End != "") {
		return analytics.Window{}, fmt.Errorf("%w: give either last, or start and end", ErrInvalidArgument)
	}
	if r.Start == "" {
		if r.End != "" {
			return analytics.Window{}, fmt.Errorf("%w: end needs start", ErrInvalidArgument)
		}
		d := defaultLast
		if r.Last != "" {
			var err error
			if d, err = parseDuration(r.Last); err != nil {
				return analytics.Window{}, err
			}
		}
		if d > maxAge {
			return analytics.Window{}, fmt.Errorf("%w: last must not exceed %s for this data", ErrInvalidArgument, days(maxAge))
		}
		return analytics.Window{Start: now.Add(-d), End: now}, nil
	}
	start, err := time.Parse(time.RFC3339, r.Start)
	if err != nil {
		return analytics.Window{}, fmt.Errorf("%w: start must be RFC 3339", ErrInvalidArgument)
	}
	end := now
	if r.End != "" {
		if end, err = time.Parse(time.RFC3339, r.End); err != nil {
			return analytics.Window{}, fmt.Errorf("%w: end must be RFC 3339", ErrInvalidArgument)
		}
	}
	start, end = start.UTC(), end.UTC()
	switch {
	case !start.Before(end):
		return analytics.Window{}, fmt.Errorf("%w: start must be before end", ErrInvalidArgument)
	case start.Before(now.Add(-maxAge)):
		return analytics.Window{}, fmt.Errorf("%w: start is beyond the %s retention of this data", ErrInvalidArgument, days(maxAge))
	case end.After(now.Add(time.Minute)):
		return analytics.Window{}, fmt.Errorf("%w: end is in the future", ErrInvalidArgument)
	}
	return analytics.Window{Start: start, End: end}, nil
}

// parseDuration accepts Go durations and a "d" (day) suffix.
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		if v, err := strconv.Atoi(n); err == nil && v > 0 {
			return time.Duration(v) * 24 * time.Hour, nil
		}
	} else if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d, nil
	}
	return 0, fmt.Errorf("%w: last must be a positive duration such as 30m, 6h or 7d", ErrInvalidArgument)
}

func days(d time.Duration) string { return fmt.Sprintf("%d-day", int(d.Hours()/24)) }

func windowView(w analytics.Window) WindowView { return WindowView{Start: w.Start, End: w.End} }

// parseTime reads an Analytics timestamp; unparsable values give zero.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}
