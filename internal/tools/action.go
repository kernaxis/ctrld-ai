package tools

import (
	"fmt"

	"github.com/kernaxis/ctrld-ai/internal/diagnostics"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// Action is a rule decision as shown to the model.
type Action struct {
	Do      int    `json:"do" jsonschema:"raw Control D action code"`
	Label   string `json:"label" jsonschema:"block, bypass, spoof or redirect"`
	Enabled bool   `json:"enabled"`
	Via     string `json:"via,omitempty" jsonschema:"redirect target: a proxy location or an address"`
}

// actionLabel names Control D action codes.
func actionLabel(do int) string { return diagnostics.ActionLabel(do) }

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
