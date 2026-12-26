package spacetype

import "testing"

func TestOf(t *testing.T) {
	for _, tt := range []struct {
		brief any
		want  string
	}{
		{map[string]any{"type": "family"}, Family},
		{map[string]any{"type": "private"}, Personal},
		{map[string]any{"type": "Personal"}, Personal},
		{map[string]any{"type": "club"}, "club"},
		{map[string]any{}, ""},
		{map[string]any{"type": 5}, ""},
		{"not a map", ""},
		{nil, ""},
	} {
		if got := Of(tt.brief); got != tt.want {
			t.Errorf("Of(%v) = %q, want %q", tt.brief, got, tt.want)
		}
	}
}

func TestIsPseudoID(t *testing.T) {
	for id, want := range map[string]bool{
		"family": true, "Private": true, "personal": true, "": false, "club": false, "abc123": false,
	} {
		if got := IsPseudoID(id); got != want {
			t.Errorf("IsPseudoID(%q) = %v, want %v", id, got, want)
		}
	}
}
