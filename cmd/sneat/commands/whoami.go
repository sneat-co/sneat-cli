package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
				email, err = lookupSessionEmail(cmd, env, sess.UID)
				if err != nil {
					return err
				}
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), email)
			return err
		},
	}
}

// Device sign-in can omit the email. Resolve it on demand, without writing
// profile data back over a session that may have changed during the lookup.
func lookupSessionEmail(cmd *cobra.Command, env Env, uid string) (string, error) {
	cfg := configFromCmd(cmd, env.Getenv)
	// A stored session has no emulator binding. Never send it to an override.
	if cfg.AuthEmulatorHost != "" {
		return "", errors.New("cannot look up the signed-in email with an auth emulator configured")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
	defer cancel()
	auth := env.NewAuthClient(cfg)
	token, err := tokensrc.New(ctx, env.Store, auth, env.Now).Token()
	if err != nil {
		return "", errors.New("could not renew the sign-in for account lookup. Run 'sneat auth login' to sign in again")
	}
	email, err := auth.LookupEmail(ctx, token.AccessToken, uid)
	if err != nil {
		return "", errors.New("could not confirm the signed-in account. Try 'sneat whoami' again")
	}
	if strings.TrimSpace(email) == "" {
		return "", errors.New("the signed-in account has no email address")
	}
	return strings.TrimSpace(email), nil
}
