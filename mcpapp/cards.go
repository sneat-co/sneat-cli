package mcpapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
)

const (
	toolContactsSearch   = "contacts_search"
	toolContactOpen      = "contact_open"
	toolContactPreview   = "contact_edit_preview"
	toolContactSave      = "contact_edit_save"
	toolHappeningOpen    = "happening_open"
	toolHappeningPreview = "happening_edit_preview"
	toolHappeningSave    = "happening_edit_save"
	toolBudgetSummary    = "budget_summary"
	reviewTTL            = 10 * time.Minute
)

type spaceInput struct {
	SpaceID string `json:"space_id" jsonschema:"Exact authorized Space ID known in this conversation and connection. Discover with spaces_list if unresolved."`
}

type cardSession struct {
	owner string
	space Space
	key   []byte
}

func (c Config) registerCards(m *mcp.Server, owner, id string, grants grantedAccess, in requestedTool, live []Space) {
	session := cardSession{owner: owner, key: c.connectionKey("sneat/editor/review/1/", id)}
	if len(live) == 1 && grants.allows(in.Name, live[0].ID) {
		session.space = live[0]
	}
	if len(grants.contacts)+len(grants.calendar) > 0 {
		mcpserver.RegisterEditor(m)
	}
	if len(grants.contacts) > 0 {
		registerContacts(m, session, c.Contacts)
	}
	if len(grants.calendar) > 0 {
		registerHappenings(m, session, c.Calendar)
	}
	if len(grants.budget) > 0 {
		registerBudget(m, session, c.Budget)
	}
}

type cardTool struct {
	name, title, description string
	editor, appOnly, write   bool
	resource                 string
	requiresWrite            bool
}

func addCardTool[In any](m *mcp.Server, tool cardTool, call func(context.Context, In) (*mcp.CallToolResult, error)) {
	meta := mcp.Meta{}
	scopes := []string{readScope}
	if tool.write || tool.requiresWrite {
		scopes = append(scopes, writeScope)
	}
	meta["securitySchemes"] = []map[string]any{{"type": "oauth2", "scopes": scopes}}
	resource := tool.resource
	if tool.editor {
		resource = mcpserver.EditorURI
	}
	if resource != "" {
		ui := map[string]any{"resourceUri": resource}
		meta["openai/outputTemplate"] = resource
		meta["openai/widgetAccessible"] = true
		if tool.appOnly {
			ui["visibility"] = []string{"app"}
			meta["openai/visibility"] = "private"
		}
		meta["ui"] = ui
	}
	openWorld := false
	description := tool.description
	if !tool.appOnly {
		description += mcpserver.SpaceTargetHint
	}
	mcp.AddTool(m, &mcp.Tool{
		Name: tool.name, Title: tool.title, Description: description, Meta: meta,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !tool.write, OpenWorldHint: &openWorld},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		result, err := call(ctx, in)
		return result, nil, err
	})
}

// cardMessage is returned by MCP as text for the person, including punctuation.
type cardMessage string

func (m cardMessage) Error() string { return string(m) }

const (
	errAccess  = cardMessage("Access to this Space was refused. Check the required permission in Connected assistants before retrying.")
	errLoad    = cardMessage("This item is unavailable. Reopen it and try again.")
	errPreview = cardMessage("Could not review these changes. Check the fields and try again.")
	errSave    = cardMessage("Could not verify the save. Reload the item to check the current values.")
	errReview  = cardMessage("This review is invalid or expired. Review the changes again.")
)

type editorCard struct {
	Kind     string        `json:"kind"`
	Title    string        `json:"title"`
	Space    string        `json:"space"`
	Target   string        `json:"target"`
	Revision any           `json:"revision"`
	Scope    string        `json:"scope,omitempty"`
	TimeZone string        `json:"time_zone,omitempty"`
	CanEdit  bool          `json:"can_edit"`
	Reason   string        `json:"reason,omitempty"`
	Fields   []editorField `json:"fields"`
}

type editorField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	Input string `json:"input,omitempty"`
}

type editorReview struct {
	Before editorCard `json:"before"`
	After  editorCard `json:"after"`
	Proof  string     `json:"proof"`
}

func cardResult(status string, data any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: status}},
		Meta:    mcp.Meta{"sneat_card": data},
	}
}

func staleCard(err error) *mcp.CallToolResult {
	if errors.Is(err, ErrEditStale) {
		return cardResult("This item changed. Reload it and review again.", map[string]bool{"stale": true})
	}
	return nil
}

// An app receives the proof exclusively in result metadata. Its signature
// covers the exact typed patch, save tool, and expiry. Each grant has its own
// key and every entry point still checks current permissions and revision.
func (s cardSession) sign(tool string, patch any, now time.Time) string {
	expiry := strconv.FormatInt(now.Add(reviewTTL).Unix(), 10)
	return expiry + "." + s.signature(tool, patch, expiry)
}

func (s cardSession) signature(tool string, patch any, expiry string) string {
	payload, err := json.Marshal(patch)
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(tool + "/" + expiry + "/"))
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s cardSession) validates(tool string, patch any, proof string, now time.Time) bool {
	until, ok := s.reviewProofExpiry(tool, patch, proof)
	return ok && now.Before(until)
}

func (s cardSession) reviewProofExpiry(tool string, patch any, proof string) (time.Time, bool) {
	expiry, signature, ok := strings.Cut(proof, ".")
	unix, err := strconv.ParseInt(expiry, 10, 64)
	return time.Unix(unix, 0), ok && err == nil && len(signature) == 43 &&
		hmac.Equal([]byte(signature), []byte(s.signature(tool, patch, expiry)))
}

func (s cardSession) review(tool string, patch any, before, after editorCard) *mcp.CallToolResult {
	return cardResult("Review the changes in the card before saving.", editorReview{
		Before: before, After: after, Proof: s.sign(tool, patch, time.Now()),
	})
}

func (s cardSession) allows(space, level string) bool {
	return space != "" && s.space.ID == space && level != ""
}

func (s cardSession) spaceTitle() string {
	if s.space.Title != "" {
		return s.space.Title
	}
	return s.space.Type
}

type budgetInput struct {
	spaceInput
	Month     string `json:"month" jsonschema:"YYYY-MM in the Space calendar"`
	ContactID string `json:"contact_id,omitempty" jsonschema:"explicit known child contact ID. Omit only when the person wants all children."`
}

var minorUnits = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func registerBudget(m *mcp.Server, s cardSession, budget *BudgetService) {
	addCardTool(m, cardTool{name: toolBudgetSummary, title: "Read budget summary",
		description: "Read monthly expected and confirmed amounts by currency and activity for the specified Space. Keep the two columns separate, and never describe unavailable values as zero."},
		func(ctx context.Context, in budgetInput) (*mcp.CallToolResult, error) {
			if !s.allows(in.SpaceID, s.space.Budget) {
				return nil, errAccess
			}
			if _, err := time.Parse("2006-01", in.Month); err != nil || len(in.ContactID) > 100 {
				return nil, cardMessage("Choose a month in YYYY-MM format and a valid contact ID if needed.")
			}
			summary, err := budget.Summary(ctx, s.owner, in.SpaceID, in.Month, in.ContactID)
			if err != nil || !validBudget(summary) {
				return &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: "A complete budget summary is unavailable."}},
					StructuredContent: BudgetSummary{},
				}, nil
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "Monthly budget summary. Expected and confirmed amounts are separate, in exact minor units."}},
				StructuredContent: summary,
			}, nil
		})
}

func validBudget(summary BudgetSummary) bool {
	if !summary.Available || !summary.Complete {
		return false
	}
	for _, row := range summary.Rows {
		if !currencyCode.MatchString(row.Currency) || strings.TrimSpace(row.Activity) == "" ||
			!minorUnits.MatchString(row.ExpectedMinor) || !minorUnits.MatchString(row.ConfirmedMinor) ||
			row.DecimalPlaces < 0 || row.DecimalPlaces > 18 {
			return false
		}
	}
	return true
}
