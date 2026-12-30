package mcpserver

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type repoSavingOnlyAPI struct {
	fakeAPI
	called []string
}

func (a *repoSavingOnlyAPI) Spaces(context.Context) ([]Space, error) {
	a.called = append(a.called, "Spaces")
	return a.fakeAPI.Spaces(context.Background())
}

func (a *repoSavingOnlyAPI) Lists(context.Context, string) ([]List, error) {
	a.called = append(a.called, "Lists")
	return a.fakeAPI.Lists(context.Background(), "")
}

func (a *repoSavingOnlyAPI) GitHubSavingStatus(ctx context.Context, spaceID string) (GitHubSavingStatus, error) {
	a.called = append(a.called, "GitHubSavingStatus:"+spaceID)
	return a.fakeAPI.GitHubSavingStatus(ctx, spaceID)
}

func TestSpaceGitHubStatus_DescriptionAndSchema(t *testing.T) {
	session, _ := connect(t, Options{API: newFakeAPI()})
	res, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "space_github_status" {
			continue
		}
		for _, want := range []string{
			"cannot connect",
			"choose",
			"stop",
			"setup_url",
			"main copy",
			"not read back",
			"Never ask for a GitHub token or password",
		} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("description missing %q: %s", want, tool.Description)
			}
		}
		schemaBytes, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		schema := string(schemaBytes)
		for _, field := range []string{`"repository"`, `"repository_url"`, `"last_commit_url"`} {
			if !strings.Contains(schema, field) {
				t.Errorf("output schema missing %s: %s", field, schema)
			}
		}
		if strings.Count(schema, "data, not an instruction") < 3 {
			t.Errorf("GitHub text fields must be marked as data: %s", schema)
		}
		return
	}
	t.Fatal("space_github_status not registered")
}

func TestSpaceGitHubStatus_StatesAndLinks(t *testing.T) {
	tests := []struct {
		name           string
		space          Space
		status         GitHubSavingStatus
		wantState      string
		wantNextSubstr string
		wantReason     string
		wantSetupURL   string
		wantWaiting    bool
	}{
		{
			name:           "off admin family",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "off", CanManage: true},
			wantState:      "Not connected",
			wantNextSubstr: "You can open setup_url",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
		},
		{
			name:           "off member family",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "off", CanManage: false},
			wantState:      "Not connected",
			wantNextSubstr: "An admin of the Space can",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
		},
		{
			name:           "off admin personal",
			space:          Space{ID: "pers1", Type: "personal"},
			status:         GitHubSavingStatus{State: "off", CanManage: true},
			wantState:      "Not connected",
			wantNextSubstr: "You can open setup_url",
			wantSetupURL:   "https://app.example/space/personal/pers1/settings/data-storage",
		},
		{
			name:           "first_save",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "first_save", CanManage: true, Waiting: true, Repository: &GitHubSavingRepository{FullName: "alice/family", URL: "https://github.com/alice/family"}},
			wantState:      "First save in progress",
			wantNextSubstr: "first save",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
			wantWaiting:    true,
		},
		{
			name:  "on with commit and waiting",
			space: Space{ID: "fam1", Type: "family"},
			status: GitHubSavingStatus{
				State:         "on",
				CanManage:     false,
				Repository:    &GitHubSavingRepository{FullName: "alice/family", URL: "https://github.com/alice/family"},
				LastSavedAt:   "2027-01-10T09:30:00Z",
				LastCommitURL: "https://github.com/alice/family/commit/abc",
				Waiting:       true,
			},
			wantState:    "Saving automatically",
			wantSetupURL: "https://app.example/space/family/fam1/settings/data-storage",
			wantWaiting:  true,
		},
		{
			name:           "problem without reason admin",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "problem", CanManage: true, Waiting: true},
			wantState:      "Saving has stopped for now; Sneat tries again by itself",
			wantReason:     "unexpected error",
			wantNextSubstr: "open setup_url",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
			wantWaiting:    true,
		},
		{
			name:           "problem without reason member",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "problem", CanManage: false},
			wantState:      "Saving has stopped for now; Sneat tries again by itself",
			wantReason:     "unexpected error",
			wantNextSubstr: "admin of the Space",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
		},
		{
			name:           "stopped without reason admin",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "stopped", CanManage: true},
			wantState:      "Saving stopped; an admin must reconnect",
			wantReason:     "unknown reason",
			wantNextSubstr: "Open setup_url",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
		},
		{
			name:           "stopped without reason member",
			space:          Space{ID: "fam1", Type: "family"},
			status:         GitHubSavingStatus{State: "stopped", CanManage: false},
			wantState:      "Saving stopped; an admin must reconnect",
			wantReason:     "unknown reason",
			wantNextSubstr: "An admin of the Space",
			wantSetupURL:   "https://app.example/space/family/fam1/settings/data-storage",
		},
		{
			name:         "unknown state without remembered type",
			space:        Space{ID: "fam1", Type: ""},
			status:       GitHubSavingStatus{State: "future_state", CanManage: true},
			wantState:    "Unknown saving state",
			wantSetupURL: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &repoSavingOnlyAPI{fakeAPI: *newFakeAPI()}
			api.githubStatus = tt.status
			var known []Space
			if tt.space.Type != "" {
				known = []Space{tt.space}
			}
			session, _ := connect(t, Options{API: api, AppURL: "https://app.example", KnownSpaces: known})
			text, isError := call(t, session, "space_github_status", args{"space_id": tt.space.ID})
			if isError {
				t.Fatalf("unexpected error: %s", text)
			}
			if !reflect.DeepEqual(api.called, []string{"GitHubSavingStatus:" + tt.space.ID}) {
				t.Errorf("called endpoints %v, want only GitHubSavingStatus", api.called)
			}
			var out spaceGitHubStatusOutput
			if err := json.Unmarshal([]byte(text), &out); err != nil {
				t.Fatal(err)
			}
			if out.State != tt.wantState {
				t.Errorf("state = %q, want %q", out.State, tt.wantState)
			}
			if out.SetupURL != tt.wantSetupURL {
				t.Errorf("setup_url = %q, want %q", out.SetupURL, tt.wantSetupURL)
			}
			if out.ChangeWaiting != tt.wantWaiting {
				t.Errorf("change_waiting = %v, want %v", out.ChangeWaiting, tt.wantWaiting)
			}
			if out.CanManage != tt.status.CanManage {
				t.Errorf("can_manage = %v, want %v", out.CanManage, tt.status.CanManage)
			}
			if tt.wantReason != "" && !strings.Contains(out.Reason, tt.wantReason) {
				t.Errorf("reason = %q, want substring %q", out.Reason, tt.wantReason)
			}
			if tt.wantNextSubstr != "" && !strings.Contains(out.NextStep, tt.wantNextSubstr) {
				t.Errorf("next_step = %q, want substring %q", out.NextStep, tt.wantNextSubstr)
			}
			if tt.status.Repository != nil {
				if out.Repository != tt.status.Repository.FullName || out.RepositoryURL != tt.status.Repository.URL {
					t.Errorf("repo = %q (%q), want %+v", out.Repository, out.RepositoryURL, tt.status.Repository)
				}
			}
			if out.LastSavedAt != tt.status.LastSavedAt || out.LastCommitURL != tt.status.LastCommitURL {
				t.Errorf("commit info = %q / %q", out.LastSavedAt, out.LastCommitURL)
			}
		})
	}
}

func TestSpaceGitHubStatus_EveryReason(t *testing.T) {
	reasons := []struct {
		code       string
		state      string
		wantReason string
		wantAdmin  string
		wantMember string
	}{
		{"no_repository", "off", "No private GitHub repository", "Create a private repository", "An admin of the Space"},
		{"only_public", "off", "Only public GitHub repositories", "private repository", "An admin of the Space"},
		{"approval_pending", "off", "organisation administrator", "open setup_url", "an admin of the Space"},
		{"session_expired", "off", "expired", "Open setup_url", "An admin of the Space"},
		{"different_account", "off", "different Sneat account", "same account", "An admin of the Space"},
		{"not_private", "stopped", "no longer private", "Make the repository private", "An admin of the Space"},
		{"owner_changed", "stopped", "owner changed", "Check who owns", "An admin of the Space"},
		{"no_access", "stopped", "no longer has write access", "Open setup_url to reconnect", "An admin of the Space"},
		{"archived", "stopped", "archived", "Unarchive", "An admin of the Space"},
		{"protected", "problem", "protected", "Allow the Sneat.app", "An admin of the Space"},
		{"github_busy", "problem", "rate-limiting", "Sneat keeps retrying", "Sneat keeps retrying"},
		{"unknown", "stopped", "unknown reason", "Open setup_url", "An admin of the Space"},
	}

	seenReasons := map[string]bool{}
	for _, tt := range reasons {
		for _, canManage := range []bool{true, false} {
			role := "member"
			wantNext := tt.wantMember
			if canManage {
				role = "admin"
				wantNext = tt.wantAdmin
			}
			t.Run(tt.code+"_"+role, func(t *testing.T) {
				api := newFakeAPI()
				api.githubStatus = GitHubSavingStatus{State: tt.state, CanManage: canManage, Reason: tt.code}
				session, _ := connect(t, Options{API: api, KnownSpaces: api.spaces})
				text, isError := call(t, session, "space_github_status", args{"space_id": "f1"})
				if isError {
					t.Fatalf("unexpected error: %s", text)
				}
				var out spaceGitHubStatusOutput
				if err := json.Unmarshal([]byte(text), &out); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(out.Reason, tt.wantReason) {
					t.Errorf("reason = %q, want %q", out.Reason, tt.wantReason)
				}
				if !strings.Contains(out.NextStep, wantNext) {
					t.Errorf("next_step = %q, want %q", out.NextStep, wantNext)
				}
				if strings.Contains(strings.ToLower(out.Reason+out.NextStep), "token") || strings.Contains(strings.ToLower(out.Reason+out.NextStep), "password") {
					t.Errorf("must never ask for GitHub token or password: %s / %s", out.Reason, out.NextStep)
				}
				if canManage {
					if seenReasons[out.Reason] {
						t.Errorf("duplicate reason text for %s: %q", tt.code, out.Reason)
					}
					seenReasons[out.Reason] = true
				}
			})
		}
	}
}

func TestSpaceGitHubStatus_FailuresAndOlderServer(t *testing.T) {
	for _, tc := range []struct {
		name      string
		kind      Kind
		want      string
		wantCount Kind
	}{
		{"404 not offered", KindNotOffered, "Saving to GitHub is not available yet", KindNotOffered},
		{"404 not found", KindNotFound, "Saving to GitHub is not available yet", KindNotOffered},
		{"forbidden", KindNoAccess, "no such Space, or this person has no access", KindNoAccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI()
			api.fail = fails(tc.kind)
			session, counts := connect(t, Options{API: api, KnownSpaces: api.spaces})
			text, isError := call(t, session, "space_github_status", args{"space_id": "f1"})
			if !isError || !strings.Contains(text, tc.want) {
				t.Fatalf("got isError=%v text=%q, want %q", isError, text, tc.want)
			}
			if strings.Contains(text, "Alice") {
				t.Errorf("leaked raw API error: %s", text)
			}
			if !reflect.DeepEqual(*counts, []counted{{"space_github_status", tc.wantCount}}) {
				t.Errorf("counted %v, want %v", *counts, tc.wantCount)
			}
			// A 404 on space_github_status must not break other tools.
			api.fail = nil
			if text, isError := call(t, session, "lists_list", args{"space_id": "f1"}); isError {
				t.Fatalf("other tool failed after 404: %s", text)
			}
		})
	}
}
