package commands

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-cli/internal/config"
	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
)

type profileAuth struct {
	fakeAuth
	lookup func(token, uid string) (string, error)
}

func (a profileAuth) LookupEmail(_ context.Context, token, uid string) (string, error) {
	return a.lookup(token, uid)
}

func TestWhoami_DeviceLoginWithoutCachedEmail(t *testing.T) {
	store := &fakeStore{load: &session.Session{UID: "owner", Project: config.DefaultProject, RefreshToken: "test-refresh"}}
	env := testEnv(store, sneatauth.Result{})
	env.NewAuthClient = func(config.Config) AuthClient {
		return profileAuth{
			fakeAuth: fakeAuth{res: sneatauth.Result{IDToken: "renewed", ExpiresIn: time.Hour}},
			lookup: func(token, uid string) (string, error) {
				if token != "renewed" || uid != "owner" {
					t.Fatal("lookup did not use the refreshed session for the original user")
				}
				return "owner@example.test", nil
			},
		}
	}
	root := Root(env)
	root.AddCommand(Whoami(env))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"whoami"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "owner@example.test\n" {
		t.Fatalf("whoami output = %q", out.String())
	}
	if store.saved != nil || store.cleared {
		t.Fatal("whoami must never overwrite a concurrent login, even on refresh")
	}
}

func TestWhoami_ProfileUnavailable(t *testing.T) {
	for _, failure := range []string{"refresh", "lookup", "no email", "emulator", "expired", "invalid"} {
		t.Run(failure, func(t *testing.T) {
			store := &fakeStore{load: &session.Session{UID: "owner", Project: config.DefaultProject}}
			env := testEnv(store, sneatauth.Result{})
			env.NewAuthClient = func(config.Config) AuthClient {
				switch failure {
				case "refresh":
					return failingAuthClient{err: errors.New("private detail")}
				case "expired":
					return failingAuthClient{err: &sneatauth.StatusError{StatusCode: 400, Message: "TOKEN_EXPIRED"}}
				}
				lookup := func(_, _ string) (string, error) {
					switch failure {
					case "lookup":
						return "", errors.New("private detail")
					case "invalid":
						return "", &sneatauth.StatusError{StatusCode: 400, Message: "INVALID_ID_TOKEN : detail"}
					}
					return "", nil
				}
				return profileAuth{fakeAuth: fakeAuth{res: sneatauth.Result{IDToken: "current"}}, lookup: lookup}
			}
			args := []string{"whoami"}
			if failure == "emulator" {
				args = append(args, "--emulator")
				env.NewAuthClient = nil
			}
			root := Root(env)
			root.AddCommand(Whoami(env))
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetArgs(args)
			err := root.Execute()
			if err == nil || strings.Contains(err.Error(), "private detail") || out.Len() != 0 {
				t.Fatalf("expected a safe error and no output, got %v and %q", err, out.String())
			}
			if strings.Contains(err.Error(), "auth login") != (failure == "expired" || failure == "invalid") {
				t.Fatalf("unexpected sign-in advice: %v", err)
			}
		})
	}
}

func TestWhoami_PrintsSession(t *testing.T) {
	store := &fakeStore{load: &session.Session{UID: "u1", Email: "a@b.c", Project: "sneat-eur3-1"}}
	env := testEnv(store, sneatauth.Result{})
	env.NewAuthClient = nil // cached email must work offline
	root := Root(env)
	root.AddCommand(Whoami(env))
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs([]string{"whoami"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if buf.String() != "a@b.c\n" {
		t.Fatalf("whoami output = %q", buf.String())
	}
}

func TestWhoami_NoSession(t *testing.T) {
	env := testEnv(&fakeStore{}, sneatauth.Result{})
	root := Root(env)
	root.AddCommand(Whoami(env))
	root.SetArgs([]string{"whoami"})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected error when not signed in")
	}
}
