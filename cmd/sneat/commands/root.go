package commands

import (
	"context"
	"io"
	"time"

	"github.com/sneat-co/sneat-ai-backend/actionspec"
	"github.com/sneat-co/sneat-ai-backend/dto4sneatai"
	"github.com/sneat-co/sneat-cli/internal/browserauth"
	"github.com/sneat-co/sneat-cli/internal/config"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/sneat-co/sneat-cli/internal/sneatauth"
	"github.com/spf13/cobra"
	"github.com/strongo/aichat/ai/aiconfig"
)

// SessionStore persists the authenticated session.
type SessionStore interface {
	Save(session.Session) error
	Load() (session.Session, error)
	Clear() error
}

// AuthClient performs Firebase auth REST calls.
type AuthClient interface {
	SignInWithPassword(ctx context.Context, email, password string) (sneatauth.Result, error)
	Refresh(ctx context.Context, refreshToken string) (sneatauth.Result, error)
	LookupEmail(ctx context.Context, idToken, uid string) (string, error)
}

// BrowserFlow runs one interactive browser sign-in.
type BrowserFlow interface {
	Run(ctx context.Context) (browserauth.Result, error)
}

// DeviceFlow runs the shared browser-approved device authorization and returns
// a normal Firebase session for the existing CLI clients.
type DeviceFlow interface {
	Run(ctx context.Context, output, errorOutput io.Writer) (sneatauth.Result, error)
	Logout(ctx context.Context, original session.Session) error
}

// Env holds injected process dependencies so commands stay unit-testable.
type Env struct {
	Getenv            func(string) string
	Now               func() time.Time
	Store             SessionStore
	NewInsecureStore  func() SessionStore
	NewAuthClient     func(cfg config.Config) AuthClient
	NewBrowserFlow    func(cfg config.Config) BrowserFlow
	NewDeviceFlow     func(cfg config.Config, issuer string, store SessionStore) (DeviceFlow, error)
	NewSpacesReader   func(cfg config.Config) (SpacesReader, error)
	NewContactsReader func(cfg config.Config) (ContactsReader, error)
	NewContactWriter  func(cfg config.Config) (ContactWriter, error)
	// NewActionsAPI builds the client for the `sneat action`/`context`/`query`
	// command families (Action Protocol, sneat-ai-backend's `/v0/sneatai/*`).
	NewActionsAPI func(cfg config.Config) (ActionsAPI, error)
	// NewMCPAPI builds what the tools of `sneat mcp serve` call.
	NewMCPAPI func(cfg config.Config) mcpserver.API
	// MCPClock is the clock for repeating a change. Nil means the real one.
	MCPClock mcpserver.Clock
	// IsTerminal reports whether interactive prompts are possible (stdin is a TTY).
	IsTerminal func() bool
	// RunContactForm collects contact fields interactively.
	RunContactForm func(*contactInput) error
	// RunTUI launches the interactive terminal UI.
	RunTUI func(spaces SpacesReader, contacts ContactsReader, deleter ContactDeleter, uid string) error
	// RunChat launches the interactive chat session. It is the composition
	// root: it builds the concrete chat processor and the aichat pipeline
	// (deterministic rules + decision chain + resolver + Context Manager +
	// main LLM + tui/chatshell) from args.
	RunChat func(args RunChatArgs) error
}

// RunChatArgs is what RunChat needs to build one chat session. It is a
// struct rather than a growing parameter list because it already carries
// both the existing slash-command dependencies (Spaces/Contacts/UID/Email)
// and the aichat MVP pipeline's config (AIConfig/NoJev/Cfg); the concrete
// readers, sneatapi client and token source RunChat's own implementation
// builds itself, the same way it already built Spaces/Contacts from cfg
// before this Feature.
type RunChatArgs struct {
	Spaces   SpacesReader
	Contacts ContactsReader
	UID      string
	Email    string
	// AIConfig is the resolved (flag > file) aichat configuration; RunChat's
	// implementation still applies SNEAT_-prefixed env vars via
	// aiconfig.Build's Deps.EnvPrefix.
	AIConfig aiconfig.Config
	// NoJev is --no-jev, kept separate from AIConfig.Decision.Provider so its
	// intent survives even if a product config file also sets
	// decision.provider (aiconfig.Deps.DisableCloudDecision).
	NoJev bool
	// Cfg is the resolved sneat-cli runtime config (API base URL, project,
	// emulators, ...), for building the Firestore readers and sneatapi
	// client RunChat's implementation needs beyond Spaces/Contacts.
	Cfg config.Config
	// CurrentSpace is the signed-in session's persisted default space
	// (session.Session.CurrentSpace), the single source of truth the aichat
	// pipeline starts in unless the user switches space mid-session
	// (coordinator ruling SPACE). Empty when the session has none set yet.
	CurrentSpace string
	// TZ is the IANA zone day/week windows and slot times resolve in
	// (coordinator ruling TIMEZONES): --tz if passed, else SNEAT_TZ, else
	// time.Local's own name (tzFromCmd's resolution order). Never empty.
	TZ string
}

// ContactDeleter deletes a contact by space and id. It is the id-based view of
// the contact write path that the interactive UI needs.
type ContactDeleter interface {
	DeleteContact(ctx context.Context, spaceID, contactID string) error
}

// ActionsAPI is the Action Protocol HTTP surface the `sneat action`,
// `sneat context` and `sneat query` command families call. It is the
// commands package's view of internal/sneatapi.Client (a subset interface so
// commands stay unit-testable against a fake).
type ActionsAPI interface {
	ActionCreate(ctx context.Context, req dto4sneatai.CreateActionRequest) (dto4sneatai.ActionResponse, error)
	ActionPatch(ctx context.Context, req dto4sneatai.PatchActionRequest) (dto4sneatai.ActionResponse, error)
	ActionGet(ctx context.Context, spaceID, actionID string) (dto4sneatai.ActionResponse, error)
	ActionValidate(ctx context.Context, req dto4sneatai.ValidateActionRequest) (dto4sneatai.ActionResponse, error)
	ActionCommit(ctx context.Context, req dto4sneatai.CommitActionRequest) (dto4sneatai.CommitActionResponse, error)
	ActionCancel(ctx context.Context, req dto4sneatai.ActionRequest) error
	Context(ctx context.Context, spaceID string) (dto4sneatai.ContextResponse, error)
	Query(ctx context.Context, req dto4sneatai.QueryRequest) (dto4sneatai.QueryResponse, error)
	Schema(ctx context.Context) (actionspec.Schema, error)
}

// Root builds the top-level `sneat` command.
func Root(env Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "sneat",
		Short:         "Sneat.app command-line interface",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.PersistentFlags().String("project", "", "Firebase project id (default sneat-eur3-1)")
	cmd.PersistentFlags().String("api-key", "", "Firebase web API key")
	cmd.PersistentFlags().String("auth-domain", "", "Firebase auth domain for browser sign-in (default sneat.app)")
	cmd.PersistentFlags().String("auth-host", "", "shared authorization server URL (default https://auth.sneat.co; HTTP loopback only for development)")
	cmd.PersistentFlags().String("api-base-url", "", "sneat-go API base URL")
	cmd.PersistentFlags().String("auth-emulator", "", "Firebase Auth emulator host, e.g. localhost:9099")
	cmd.PersistentFlags().String("firestore-emulator", "", "Firestore emulator host, e.g. localhost:8080")
	cmd.PersistentFlags().Bool("emulator", false, "use local Auth+Firestore emulators on default ports")
	addFormatFlags(cmd)
	return cmd
}
