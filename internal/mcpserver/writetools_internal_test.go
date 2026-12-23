package mcpserver

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The action alone decides, and every other shape of answer is named for
// the logs and refused.
func TestHumanAnswer(t *testing.T) {
	for _, tc := range []struct {
		responses mcp.InputResponseMap
		answer    string
		accepted  bool
	}{
		{nil, "missing", false},
		{mcp.InputResponseMap{"other_id": &mcp.ElicitResult{Action: "accept"}}, "missing", false},
		{mcp.InputResponseMap{confirmInput: (*mcp.ElicitResult)(nil)}, "unexpected_type", false},
		{mcp.InputResponseMap{confirmInput: &mcp.ElicitResult{Action: "accept"}}, "accept", true},
		{mcp.InputResponseMap{confirmInput: &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm": false}}}, "accept", true},
		{mcp.InputResponseMap{confirmInput: &mcp.ElicitResult{Action: "decline"}}, "decline", false},
		{mcp.InputResponseMap{confirmInput: &mcp.ElicitResult{Action: "cancel"}}, "cancel", false},
		{mcp.InputResponseMap{confirmInput: &mcp.ElicitResult{Action: "yes"}}, "other:yes", false},
	} {
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{RequestState: "s", InputResponses: tc.responses}}
		h := humanAnswer(req)
		if h.State != "s" || h.Answer != tc.answer || h.Accepted != tc.accepted {
			t.Errorf("%v: %+v", tc.responses, h)
		}
	}
}
