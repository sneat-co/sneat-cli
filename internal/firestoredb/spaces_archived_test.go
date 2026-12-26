package firestoredb

import (
	"reflect"
	"testing"
)

func TestSpacesFromUser_LeavesOutArchivedSpaces(t *testing.T) {
	active := map[string]any{"type": "family", "status": "active"}
	noStatus := map[string]any{"type": "group"}
	got := spacesFromUser(map[string]any{"spaces": map[string]any{
		"active":   active,
		"noStatus": noStatus,
		"archived": map[string]any{"type": "family", "status": "archived"},
		"odd":      "not a map",
	}})
	want := map[string]any{"active": active, "noStatus": noStatus, "odd": "not a map"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spacesFromUser() = %v, want %v", got, want)
	}
}
