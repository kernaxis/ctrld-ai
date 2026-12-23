package mcpserver

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/httpserver"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// writeAnnotations marks tools that change the account without deleting
// anything. Idempotent is true for the "set" tools: repeating one with the
// same arguments changes nothing more.
func writeAnnotations(idempotent bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(false), IdempotentHint: idempotent, OpenWorldHint: new(true)}
}

// destructiveAnnotations marks the two-step deletion tools.
func destructiveAnnotations() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(true), IdempotentHint: false, OpenWorldHint: new(true)}
}

func addTool[In, Out any](s *mcp.Server, ann *mcp.ToolAnnotations, name, title, description string, h func(context.Context, In) (Out, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Title: title, Description: description, Annotations: ann},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			out, err := h(ctx, in)
			return nil, out, err
		})
}

// addDestructive registers a deletion tool. When the client can ask its user
// (protocol 2026-07-28 multi-round-trip requests with form elicitation), the
// deletion is confirmed by the person, and the confirmation_token is not
// used; otherwise the two-step token flow applies. Each call logs one
// "destructive confirmation" line describing the exchange, never the
// content the client returned.
func addDestructive[In, P any](s *mcp.Server, logger *slog.Logger, name, title, description string, h func(context.Context, In) (tools.DeleteResult[P], error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Title: title, Description: description, Annotations: destructiveAnnotations()},
		func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, tools.DeleteResult[P], error) {
			var none tools.DeleteResult[P]
			attrs := confirmationAttrs(ctx, req)
			ask := canAskUser(req)
			if ask {
				h := humanAnswer(req)
				ctx = tools.WithHumanConfirmation(ctx, h)
				if h.State != "" {
					attrs = append(attrs, slog.String("round", "answer"), slog.String("answer", h.Answer))
					attrs = append(attrs, answerAttrs(req)...)
				} else {
					attrs = append(attrs, slog.String("round", "ask"))
				}
			} else {
				attrs = append(attrs, slog.String("round", "token"))
			}
			out, err := h(ctx, in)
			switch {
			case err != nil:
				attrs = append(attrs, slog.String("result", "error"), slog.String("error", err.Error()))
			case out.Prompt != nil:
				attrs = append(attrs, slog.String("result", "input_required"))
			case out.Deleted:
				attrs = append(attrs, slog.String("result", "deleted"))
			case out.ConfirmationToken != "":
				attrs = append(attrs, slog.String("result", "token_issued"))
			default:
				attrs = append(attrs, slog.String("result", "not_deleted"))
			}
			logger.LogAttrs(ctx, slog.LevelInfo, "destructive confirmation", append(attrs, slog.String("tool", name))...)
			if err != nil || out.Prompt == nil {
				return nil, out, err
			}
			return &mcp.CallToolResult{
				// An empty array, not null, as other implementations send.
				Content: []mcp.Content{},
				InputRequests: mcp.InputRequestMap{confirmInput: &mcp.ElicitParams{
					Mode:            "form",
					Message:         out.Prompt.Message,
					RequestedSchema: confirmSchema,
				}},
				RequestState: out.Prompt.State,
			}, none, nil
		})
}

// confirmationAttrs describes what the client declared, for debugging an
// exchange with a client that does not show the confirmation.
func confirmationAttrs(ctx context.Context, req *mcp.CallToolRequest) []slog.Attr {
	elicitation := "none"
	if caps := req.ClientCapabilities(); caps != nil && caps.Elicitation != nil {
		switch e := caps.Elicitation; {
		case e.Form != nil && e.URL != nil:
			elicitation = "form,url"
		case e.Form != nil:
			elicitation = "form"
		case e.URL != nil:
			elicitation = "url"
		default:
			elicitation = "form (implicit)"
		}
	}
	client := ""
	if info := req.ClientInfo(); info != nil {
		client = info.Name + "/" + info.Version
	}
	return []slog.Attr{
		slog.String("request_id", httpserver.RequestIDFromContext(ctx)),
		slog.String("protocol", req.ProtocolVersion()),
		slog.String("client", client),
		slog.String("elicitation", elicitation),
	}
}

// answerAttrs describes the input responses of a retried call: which IDs
// came back and, for the confirmation, its action and the names of the
// content fields. Values are never logged: a client may return any text.
func answerAttrs(req *mcp.CallToolRequest) []slog.Attr {
	ids := make([]string, 0, len(req.Params.InputResponses))
	for id := range req.Params.InputResponses {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	attrs := []slog.Attr{slog.Int("input_responses", len(ids)), slog.String("input_response_ids", strings.Join(ids, ","))}
	if r, ok := req.Params.InputResponses[confirmInput].(*mcp.ElicitResult); ok {
		keys := make([]string, 0, len(r.Content))
		for k := range r.Content {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		attrs = append(attrs, slog.String("content_fields", strings.Join(keys, ",")))
	}
	return attrs
}

// multiRoundTripProtocol is the first protocol version with multi-round-trip
// requests (SEP-2322), which elicitation needs on a stateless server.
const multiRoundTripProtocol = "2026-07-28"

// confirmInput is the ID of the confirmation input request.
const confirmInput = "confirm_deletion"

// confirmSchema asks for nothing but the answer. ChatGPT shows a form
// without fields as an allow / refuse dialog, and shows nothing for a
// form with fields (observed with a required boolean): the action alone
// carries the decision.
var confirmSchema = map[string]any{
	"type":       "object",
	"properties": map[string]any{},
}

// canAskUser reports whether the client of req can ask its user: a protocol
// with multi-round-trip requests and form elicitation (both form and url
// absent means form, for compatibility).
func canAskUser(req *mcp.CallToolRequest) bool {
	if req.ProtocolVersion() < multiRoundTripProtocol {
		return false
	}
	caps := req.ClientCapabilities()
	if caps == nil || caps.Elicitation == nil {
		return false
	}
	return caps.Elicitation.Form != nil || caps.Elicitation.URL == nil
}

// humanAnswer reads the person's answer from a retried call. Only the
// action decides (accept: the user confirmed); a missing answer, or any
// other action, is a refusal. Answer names it for the logs: accept,
// decline, cancel, missing (no response under the expected ID),
// unexpected_type, or "other:" and the action received.
func humanAnswer(req *mcp.CallToolRequest) tools.HumanConfirmation {
	h := tools.HumanConfirmation{State: req.Params.RequestState, Answer: "missing"}
	raw, present := req.Params.InputResponses[confirmInput]
	r, ok := raw.(*mcp.ElicitResult)
	switch {
	case !present:
	case !ok || r == nil:
		h.Answer = "unexpected_type"
	case r.Action == "accept", r.Action == "decline", r.Action == "cancel":
		h.Answer = r.Action
		h.Accepted = r.Action == "accept"
	default:
		h.Answer = "other:" + r.Action
	}
	return h
}

const (
	writeNote = " Changes take effect on the Control D resolvers immediately. The result shows the state before and the state read back after;" +
		" with dry_run it shows the expected state and changes nothing. If the result says the change was sent, do not repeat the call."
	confirmNote = " Confirmed before anything is deleted: if the MCP client can ask its user (elicitation), the user is asked to confirm and the result says whether it was deleted." +
		" Otherwise two steps: called without confirmation_token, it deletes nothing and returns a preview and a token valid for 5 minutes;" +
		" show the preview to the user and call again with the same arguments and the token to delete. This cannot be undone."
)

// registerWriteTools adds the write tools, and the destructive ones when
// enabled.
func registerWriteTools(s *mcp.Server, t *tools.Service, logger *slog.Logger) {
	if !t.HasWrites() {
		return
	}
	addTool(s, writeAnnotations(false), "create_custom_rules", "Create custom rules",
		"Create custom rules on a profile, all with the same action: block, bypass, spoof (answer with an address) or redirect (through a proxy location). A plain hostname also covers its subdomains; *.example.com covers subdomains only; for a subdomain the closest pattern wins. Patterns that already have a rule are refused: use update_custom_rule."+writeNote,
		t.CreateCustomRules)
	addTool(s, writeAnnotations(true), "update_custom_rule", "Update a custom rule",
		"Change one custom rule's action, folder or state; omitted fields keep their value. A disabled rule no longer matches."+writeNote,
		t.UpdateCustomRule)
	addTool(s, writeAnnotations(false), "create_rule_folder", "Create a rule folder",
		"Create an empty custom-rule folder in a profile. Rules are put in it with create_custom_rules or update_custom_rule."+writeNote,
		t.CreateRuleFolder)
	addTool(s, writeAnnotations(true), "update_rule_folder", "Update a rule folder",
		"Rename a custom-rule folder or enable or disable it. Disabling a folder affects every rule in it."+writeNote,
		t.UpdateRuleFolder)
	addTool(s, writeAnnotations(true), "set_profile_filter", "Set a filter",
		"Turn a profile's native or third-party blocklist filter on or off, optionally at a strength level."+writeNote,
		t.SetProfileFilter)
	addTool(s, writeAnnotations(true), "set_profile_service", "Set a service rule",
		"Block, bypass or redirect a service (an app or site from the catalog) on a profile, or enable or disable the profile's existing rule for it. A disabled service rule is not a bypass."+writeNote,
		t.SetProfileService)
	addTool(s, writeAnnotations(true), "set_default_rule", "Set the default rule",
		"Set what a profile does with queries no custom rule, service or filter decides: bypass, block or redirect. Block applies to everything not explicitly bypassed, for every endpoint enforcing the profile."+writeNote,
		t.SetDefaultRule)
	addTool(s, writeAnnotations(true), "set_profile_option", "Set a profile option",
		"Set a profile option (see get_profile_settings): enable a toggle, choose a dropdown value or fill a field; enabled false returns it to its default."+writeNote,
		t.SetProfileOption)
	addTool(s, writeAnnotations(false), "create_profile", "Create a profile",
		"Create a blank profile, or a copy of an existing one with clone_from. A profile does nothing until an endpoint enforces it."+writeNote,
		t.CreateProfile)
	addTool(s, writeAnnotations(true), "update_profile", "Rename a profile",
		"Rename a profile. Names must be unique: tools resolve profiles by name."+writeNote,
		t.UpdateProfile)
	addTool(s, writeAnnotations(false), "create_endpoint", "Create an endpoint",
		"Create an endpoint (a device, router or network resolving through Control D) enforcing a profile, and return its resolver addresses."+writeNote,
		t.CreateEndpoint)
	addTool(s, writeAnnotations(true), "update_endpoint", "Update an endpoint",
		"Rename an endpoint, change the profiles it enforces (second_profile none removes the second one) or its analytics level; omitted fields keep their value. A profile change applies to every device using the endpoint."+writeNote,
		t.UpdateEndpoint)

	if !t.HasDestructive() {
		return
	}
	addDestructive(s, logger, "delete_custom_rules", "Delete custom rules",
		"Delete up to 50 custom rules of a profile."+confirmNote,
		t.DeleteCustomRules)
	addDestructive(s, logger, "delete_rule_folder", "Delete a rule folder",
		"Delete a custom-rule folder and every rule in it."+confirmNote,
		t.DeleteRuleFolder)
	addDestructive(s, logger, "delete_profile", "Delete a profile",
		"Delete a profile. Refused while an endpoint enforces it."+confirmNote,
		t.DeleteProfile)
	addDestructive(s, logger, "delete_endpoint", "Delete an endpoint",
		"Delete an endpoint: every device using its resolvers stops resolving through Control D, and its resolver addresses are lost."+confirmNote,
		t.DeleteEndpoint)
}
