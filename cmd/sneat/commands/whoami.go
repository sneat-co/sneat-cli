package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"github.com/sneat-co/sneat-cli/internal/tokensrc"
	"github.com/spf13/cobra"
)

// Whoami prints the email of the currently signed-in user (no UID or Firebase
// project ID).
func Whoami(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Print the currently signed-in user",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := env.Store.Load()
			if err != nil {
				return err
			}
			email := strings.TrimSpace(sess.Email)
			if email == "" {
				email, err = lookupSessionEmail(cmd, env, sess)
				if err != nil {
					return err
				}
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), email)
			return err
		},
	}
}

// Use a single snapshot. A refresh for this lookup must never overwrite
// a concurrent login or restore a session after logout.
type accountSnapshot struct{ sess session.Session }

func (s accountSnapshot) Load() (session.Session, error) { return s.sess, nil }
func (accountSnapshot) Save(session.Session) error       { return nil }

// Device sign-in can omit the email. Look it up on demand without caching it.
func lookupSessionEmail(cmd *cobra.Command, env Env, sess session.Session) (string, error) {
	cfg := configFromCmd(cmd, env.Getenv)
	// A stored session has no emulator binding. Never send it to an override.
	if cfg.AuthEmulatorHost != "" {
		return "", errors.New("cannot look up the signed-in email with an auth emulator configured")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
	defer cancel()
	auth := env.NewAuthClient(cfg)
	token, err := tokensrc.New(ctx, accountSnapshot{sess}, auth, env.Now).Token()
	if err != nil {
		return "", accountLookupError(err)
	}
	email, err := auth.LookupEmail(ctx, token.AccessToken, sess.UID)
	if err != nil {
		return "", accountLookupError(err)
	}
	if strings.TrimSpace(email) == "" {
		return "", errors.New("the signed-in account has no email address")
	}
	return strings.TrimSpace(email), nil
}

// Keep raw provider and transport errors out of the terminal.
func accountLookupError(err error) error {
	if status, ok := errors.AsType[*sneatauth.StatusError](err); ok {
		code, _, _ := strings.Cut(status.Message, " ")
		if status.SignInEnded() || code == "INVALID_ID_TOKEN" {
			return errors.New("sign-in is no longer valid. Run 'sneat auth login' to sign in again")
		}
	}
	return errors.New("could not confirm the signed-in account. Try 'sneat whoami' again")
}
