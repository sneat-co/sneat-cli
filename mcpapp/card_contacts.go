package mcpapp

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type contactSearchInput struct {
	spaceInput
	Query string `json:"query,omitempty" jsonschema:"search the contact names, or leave empty for the first page"`
}

type contactOpenInput struct {
	spaceInput
	ContactID string `json:"contact_id" jsonschema:"the exact contact ID from contacts_search"`
}

type contactPatch struct {
	contactOpenInput
	Revision *int `json:"revision"`
	ContactChanges
}

type contactSaveInput struct {
	contactPatch
	Proof string `json:"proof"`
}

func registerContacts(m *mcp.Server, s cardSession, service *ContactService) {
	addCardTool(m, cardTool{name: toolContactsSearch, title: "Find contacts", editor: true,
		description: "Open the contact search card for an authorized Space. If several names match, let the person pick. Never switch to a different Space to reach contacts."},
		func(ctx context.Context, in contactSearchInput) (*mcp.CallToolResult, error) {
			if !s.allows(in.SpaceID, s.space.Contacts) {
				return nil, errAccess
			}
			if utf8.RuneCountInString(in.Query) > 100 {
				return nil, errLoad
			}
			found, err := service.Search(ctx, s.owner, in.SpaceID, strings.TrimSpace(in.Query))
			if err != nil {
				return nil, errLoad
			}
			found.Contacts = append([]ContactSummary{}, found.Contacts...)
			result := cardResult("Choose a contact in the card.", map[string]string{
				"kind": "contacts", "space": s.spaceTitle(),
			})
			result.StructuredContent = found
			return result, nil
		})
	addCardTool(m, cardTool{name: toolContactOpen, title: "Open contact", editor: true,
		description: "Open a contact's name card from contacts_search. Use this card for edits, which only the person can review and save."},
		func(ctx context.Context, in contactOpenInput) (*mcp.CallToolResult, error) {
			if !s.allows(in.SpaceID, s.space.Contacts) {
				return nil, errAccess
			}
			profile, err := service.Get(ctx, s.owner, in.SpaceID, in.ContactID)
			if err != nil || profile.ID != in.ContactID {
				return nil, errLoad
			}
			card := s.contactCard(profile)
			result := cardResult("Contact ready in the card.", card)
			result.StructuredContent = map[string]string{
				"name": profile.Title, "first_name": profile.FirstName, "last_name": profile.LastName,
				"nickname": profile.Nickname, "full_name": profile.FullName,
			}
			return result, nil
		})
	addCardTool(m, cardTool{name: toolContactPreview, title: "Review contact changes", editor: true, appOnly: true},
		func(ctx context.Context, patch contactPatch) (*mcp.CallToolResult, error) {
			if !s.allows(patch.SpaceID, s.space.Contacts) || s.space.Contacts != "write" {
				return nil, errAccess
			}
			if patch.Revision == nil || !patch.normalize() {
				return nil, errPreview
			}
			current, err := service.Get(ctx, s.owner, patch.SpaceID, patch.ContactID)
			if err != nil || current.ID != patch.ContactID {
				return nil, errLoad
			}
			if current.Revision != *patch.Revision {
				return staleCard(ErrEditStale), nil
			}
			after := current
			applyName(patch.FirstName, &after.FirstName)
			applyName(patch.LastName, &after.LastName)
			applyName(patch.Nickname, &after.Nickname)
			if current == after {
				return nil, errPreview
			}
			return s.review(toolContactSave, patch, s.contactCard(current), s.contactCard(after)), nil
		})
	addCardTool(m, cardTool{name: toolContactSave, title: "Save reviewed contact changes", editor: true, appOnly: true, write: true},
		func(ctx context.Context, in contactSaveInput) (*mcp.CallToolResult, error) {
			patch := in.contactPatch
			if !s.allows(patch.SpaceID, s.space.Contacts) || s.space.Contacts != "write" {
				return nil, errAccess
			}
			if patch.Revision == nil || !patch.normalize() || !s.validates(toolContactSave, patch, in.Proof, time.Now()) {
				return nil, errReview
			}
			saved, err := service.Save(ctx, s.owner, patch.SpaceID, patch.ContactID, *patch.Revision, patch.ContactChanges)
			if stale := staleCard(err); stale != nil {
				return stale, nil
			}
			if err != nil || saved.ID != patch.ContactID {
				return nil, errSave
			}
			return cardResult("Contact saved.", s.contactCard(saved)), nil
		})
}

func (p *contactPatch) normalize() bool {
	for _, value := range []*string{p.FirstName, p.LastName, p.Nickname} {
		if value != nil {
			*value = strings.TrimSpace(*value)
			if utf8.RuneCountInString(*value) > 100 {
				return false
			}
		}
	}
	return true
}

func applyName(changed *string, field *string) {
	if changed != nil {
		*field = *changed
	}
}

func (s cardSession) contactCard(profile ContactProfile) editorCard {
	card := editorCard{
		Kind: "contact", Title: profile.Title, Space: s.spaceTitle(), Target: profile.ID, Revision: profile.Revision,
		CanEdit: s.space.Contacts == "write",
		Fields: []editorField{
			{Key: "first_name", Label: "First name", Value: profile.FirstName, Input: "text"},
			{Key: "last_name", Label: "Last name", Value: profile.LastName, Input: "text"},
			{Key: "nickname", Label: "Nickname", Value: profile.Nickname, Input: "text"},
		},
	}
	if profile.FullName != "" {
		card.Fields = append(card.Fields, editorField{Key: "full_name", Label: "Display name", Value: profile.FullName})
		card.Reason = "The separate display name stays the same when you edit these names."
	}
	return card
}
