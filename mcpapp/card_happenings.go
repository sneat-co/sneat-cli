package mcpapp

import (
	"context"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type happeningInput struct {
	spaceInput
	HappeningID string `json:"happening_id" jsonschema:"the exact event_id from events_list"`
}

type happeningSaveInput struct {
	HappeningPatch
	Proof string `json:"proof"`
}

func registerHappenings(m *mcp.Server, s cardSession, service *CalendarService) {
	addCardTool(m, cardTool{name: toolHappeningOpen, title: "Open happening details", editor: true,
		description: "Open the happening selected from the calendar in its authorized Space, including an editor when available. Ask the person to review and save any edits in the card."},
		func(ctx context.Context, in happeningInput) (*mcp.CallToolResult, error) {
			if !s.allows(in.SpaceID, s.space.Calendar) {
				return nil, errAccess
			}
			view, err := service.Get(ctx, s.owner, in.SpaceID, in.HappeningID)
			if err != nil {
				return nil, errLoad
			}
			result := cardResult("Happening details ready in the card.", s.happeningCard(in.HappeningID, view))
			result.StructuredContent = map[string]any{"title": view.Title, "summary": view.Summary, "description": view.Description, "schedule": view.Schedule}
			return result, nil
		})
	addCardTool(m, cardTool{name: toolHappeningPreview, title: "Review happening changes", editor: true, appOnly: true},
		func(ctx context.Context, patch HappeningPatch) (*mcp.CallToolResult, error) {
			if !s.allows(patch.SpaceID, s.space.Calendar) {
				return nil, errAccess
			}
			if !validHappeningEdit(patch) {
				return nil, errPreview
			}
			before, err := service.Get(ctx, s.owner, patch.SpaceID, patch.HappeningID)
			if err != nil {
				return nil, errLoad
			}
			if before.Revision != patch.Revision {
				return staleCard(ErrEditStale), nil
			}
			if !before.CanEdit || before.Scope != patch.Scope || (patch.Schedule != nil && !before.CanReschedule) {
				return nil, errPreview
			}
			after, err := service.Preview(ctx, s.owner, patch)
			if stale := staleCard(err); stale != nil {
				return stale, nil
			}
			if err != nil {
				return nil, errPreview
			}
			return s.review(toolHappeningSave, patch, s.happeningCard(patch.HappeningID, before), s.happeningCard(patch.HappeningID, after)), nil
		})
	addCardTool(m, cardTool{name: toolHappeningSave, title: "Save reviewed happening changes", editor: true, appOnly: true, write: true},
		func(ctx context.Context, in happeningSaveInput) (*mcp.CallToolResult, error) {
			if !s.allows(in.SpaceID, s.space.Calendar) {
				return nil, errAccess
			}
			if !s.validates(toolHappeningSave, in.HappeningPatch, in.Proof, time.Now()) {
				return nil, errReview
			}
			saved, err := service.Save(ctx, s.owner, in.HappeningPatch)
			if stale := staleCard(err); stale != nil {
				return stale, nil
			}
			if err != nil {
				return nil, errSave
			}
			return cardResult("Happening saved.", s.happeningCard(in.HappeningID, saved)), nil
		})
}

func validHappeningEdit(patch HappeningPatch) bool {
	if patch.Revision == "" || (patch.Scope != "single" && patch.Scope != "series") ||
		(patch.Title == nil && patch.Summary == nil && patch.Description == nil && patch.Schedule == nil) {
		return false
	}
	var textBytes int
	for _, value := range []*string{patch.Title, patch.Summary, patch.Description} {
		if value != nil {
			textBytes += len(*value)
		}
	}
	return textBytes <= 7<<10 && (patch.Title == nil || strings.TrimSpace(*patch.Title) != "")
}

func (s cardSession) happeningCard(id string, view HappeningView) editorCard {
	card := editorCard{
		Kind: "happening", Title: view.Title, Space: s.spaceTitle(), Target: id, Revision: view.Revision,
		Scope: view.Scope, TimeZone: s.space.TimeZone, CanEdit: view.CanEdit, Reason: view.Reason,
		Fields: []editorField{
			{Key: "title", Label: "Title", Value: view.Title, Input: "text"},
			{Key: "summary", Label: "Summary", Value: view.Summary, Input: "textarea"},
			{Key: "description", Label: "Description", Value: view.Description, Input: "textarea"},
		},
	}
	if schedule := view.Schedule; schedule != nil {
		date, clock := "", ""
		if view.CanReschedule {
			date, clock = "date", "time"
		}
		card.Fields = append(card.Fields,
			editorField{Key: "start_date", Label: "Start date", Value: schedule.StartDate, Input: date},
			editorField{Key: "start_time", Label: "Start time", Value: schedule.StartTime, Input: clock},
			editorField{Key: "end_date", Label: "End date", Value: schedule.EndDate, Input: date},
			editorField{Key: "end_time", Label: "End time", Value: schedule.EndTime, Input: clock},
		)
	}
	return card
}
