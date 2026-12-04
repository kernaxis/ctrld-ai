package tools

import (
	"fmt"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// Action is a rule decision as shown to the model.
type Action struct {
	Do      int    `json:"do" jsonschema:"raw Control D action code"`
	Label   string `json:"label" jsonschema:"block, bypass, spoof or redirect"`
	Enabled bool   `json:"enabled"`
	Via     string `json:"via,omitempty" jsonschema:"redirect target: a proxy location or an address"`
}

// actionLabel names Control D action codes (docs/controld-api).
func actionLabel(do int) string {
	switch do {
	case 0:
		return "block"
	case 1:
		return "bypass"
	case 2:
		return "spoof"
	case 3:
		return "redirect"
	}
	return fmt.Sprintf("unknown(%d)", do)
}

// actionCode parses a label back into a code for filters.
func actionCode(label string) (int, error) {
	for do := 0; do <= 3; do++ {
		if actionLabel(do) == label {
			return do, nil
		}
	}
	return 0, fmt.Errorf("%w: action must be block, bypass, spoof or redirect", ErrInvalidArgument)
}

func actionOf(a management.Action) Action {
	do := int(a.Do)
	return Action{Do: do, Label: actionLabel(do), Enabled: a.Status == 1, Via: a.Via}
}
