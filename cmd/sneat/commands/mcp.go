package commands

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sneat-co/sneat-cli/internal/mcplocal"
	"github.com/sneat-co/sneat-cli/internal/mcpserver"
	"github.com/sneat-co/sneat-cli/internal/session"
	"github.com/spf13/cobra"
)

const (
	signInHelp = "To sign in, the person runs this in a terminal: sneat auth login"
	turnOnHelp = "The Sneat connection is turned off. Do not repeat the call. To turn it on, the person runs this in a terminal: sneat mcp on"
)

// MCP builds the `sneat mcp` command group: the connection that lets an AI
// assistant on this computer use the signed-in person's Spaces.
func MCP(env Env, version string) *cobra.Command {
	cmd := &cobra.Command{Use: "mcp", Short: "Let an AI assistant on this computer use your Spaces"}
	cmd.AddCommand(mcpServe(env, version), mcpOn(env), mcpOff(), mcpStatus(env))
	return cmd
}

func mcpStore() (*mcplocal.Store, error) {
	dir, err := osUserConfigDir()
	if err != nil {
		return nil, err
	}
	return mcplocal.New(filepath.Join(dir, "sneat")), nil
}

func mcpServe(env Env, version string) *cobra.Command {
	var stdio bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Answer an assistant over standard input and output (the assistant starts this)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !stdio {
				return errors.New("add --stdio: an assistant on this computer is the only one that can connect")
			}
			store, err := mcpStore()
			if err != nil {
				return err
			}
			// Standard output belongs to the protocol. Notes go to standard error.
			if on, _ := store.On(); !on {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "The connection is off. Turn it on with: sneat mcp on")
			}
			if _, err := env.Store.Load(); errors.Is(err, session.ErrNoSession) {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Nobody is signed in. Sign in with: sneat auth login")
			}
			server := mcpserver.New(mcpserver.Options{
				API:        env.NewMCPAPI(configFromCmd(cmd, env.Getenv)),
				Version:    version,
				SignInHelp: signInHelp,
				Gate: func() string {
					if on, _ := store.On(); !on {
						return turnOnHelp
					}
					return ""
				},
				Count: func(tool string, failed mcpserver.Kind) {
					// A lost count must not break the tool.
					_ = store.Count(env.Now(), tool, string(failed))
				},
				Clock: env.MCPClock,
			})
			return serveMCP(cmd.Context(), server, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&stdio, "stdio", false, "use standard input and output")
	return cmd
}

// serveMCP answers until the assistant closes in.
func serveMCP(ctx context.Context, server *mcp.Server, in io.Reader, out io.Writer) error {
	return server.Run(ctx, &mcp.IOTransport{Reader: io.NopCloser(in), Writer: nopWriteCloser{out}})
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func mcpOn(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "on",
		Short: "Allow the assistants that you set up to use your Spaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := mcpStore()
			if err != nil {
				return err
			}
			program, err := sneatProgram()
			if err != nil {
				return err
			}
			if err = store.Turn(true); err != nil {
				return err
			}
			var text strings.Builder
			text.WriteString("The connection is on. An assistant that you set up below can read your Spaces and add to them.\n" +
				"What it reads goes to the company that runs the assistant.\n" +
				"Turn it off with: sneat mcp off\n")
			if _, signedIn := mcpSignIn(env); !signedIn {
				text.WriteString("\nYou are not signed in yet. Sign in with: sneat auth login\n")
			}
			text.WriteString("\n" + mcpSetup(program, runtime.GOOS))
			_, err = io.WriteString(cmd.OutOrStdout(), text.String())
			return err
		},
	}
}

func mcpOff() *cobra.Command {
	return &cobra.Command{
		Use:   "off",
		Short: "Refuse every call from an assistant",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := mcpStore()
			if err != nil {
				return err
			}
			if err = store.Turn(false); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "The connection is off. Every call from an assistant is refused, also from one that is running now.")
			return err
		},
	}
}

// mcpServeArgs start the server.
var mcpServeArgs = []string{"mcp", "serve", "--stdio"}

// mcpSetup is what the person pastes to set up an assistant.
func mcpSetup(program, goos string) string {
	type server struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	// These types always have a JSON form.
	config, _ := jsonv2.Marshal(map[string]map[string]server{
		"mcpServers": {"sneat": {Command: program, Args: mcpServeArgs}},
	}, jsontext.WithIndent("  "))
	return "Claude Code: run this command\n\n" +
		"claude mcp add --scope user sneat -- " + shellQuote(program, goos) + " " + strings.Join(mcpServeArgs, " ") + "\n\n" +
		"Claude Desktop: open Settings, Developer, Edit Config, paste this and restart Claude.\n" +
		"If the file already has \"mcpServers\", add only the \"sneat\" part to it.\n\n" +
		string(config) + "\n"
}

var plainPath = regexp.MustCompile(`^[A-Za-z0-9/._+:-]+$`)

// shellQuote quotes a path that a shell would split or change.
func shellQuote(path, goos string) string {
	switch {
	case plainPath.MatchString(path):
		return path
	case goos == "windows":
		return `"` + path + `"`
	default:
		return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}
}

// Seams over the search for this program, for tests.
var (
	osExecutable = os.Executable
	execLookPath = exec.LookPath
)

// sneatProgram returns the path of this program for a configuration file. An
// assistant does not look in the shell's PATH, so the path is absolute. The one
// on PATH is better if it is the same program: a package manager keeps it when
// it installs a new version.
func sneatProgram() (string, error) {
	program, err := osExecutable()
	if err != nil {
		return "", err
	}
	onPath, err := execLookPath("sneat")
	if err != nil || !filepath.IsAbs(onPath) {
		return program, nil
	}
	this, err1 := os.Stat(program)
	that, err2 := os.Stat(onPath)
	if err1 == nil && err2 == nil && os.SameFile(this, that) {
		return onPath, nil
	}
	return program, nil
}

// mcpSignIn describes the sign-in, and reports whether there is one.
func mcpSignIn(env Env) (text string, signedIn bool) {
	sess, err := env.Store.Load()
	switch {
	case errors.Is(err, session.ErrNoSession):
		return "not signed in. Sign in with: sneat auth login", false
	case err != nil:
		return "cannot be read: " + err.Error(), false
	case sess.Email == "":
		return "signed in", true
	}
	return "signed in as " + sess.Email, true
}

// mcpStatusData is `sneat mcp status` for --json and --yaml.
type mcpStatusData struct {
	On        bool           `json:"on"`
	SignedIn  bool           `json:"signedIn"`
	Usage     mcplocal.Usage `json:"usage"`
	UsageFile string         `json:"usageFile"`
}

func mcpStatus(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the sign-in, whether the connection is on, and how often each tool was used",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format, err := formatFromCmd(cmd, fmtTable)
			if err != nil {
				return err
			}
			store, err := mcpStore()
			if err != nil {
				return err
			}
			on, err := store.On()
			if err != nil {
				return fmt.Errorf("the connection is off, because its setting cannot be read: %w. Set it again with: sneat mcp on", err)
			}
			usage, err := store.Usage()
			if err != nil {
				return err
			}
			signIn, signedIn := mcpSignIn(env)
			headers, rows := usageTable(usage)
			w := cmd.OutOrStdout()
			if format != fmtTable {
				return renderOutput(w, format, mcpStatusData{On: on, SignedIn: signedIn, Usage: usage, UsageFile: store.UsagePath()}, headers, rows)
			}
			state := "off. Turn it on with: sneat mcp on"
			if on {
				state = "on"
			}
			if _, err = fmt.Fprintf(w, "Sign-in:    %s\nConnection: %s\n", signIn, state); err != nil {
				return err
			}
			if len(rows) == 0 {
				_, err = fmt.Fprintln(w, "Use:        none yet")
				return err
			}
			if _, err = fmt.Fprintf(w, "Use:        counted in %s\n", store.UsagePath()); err != nil {
				return err
			}
			return writeTable(w, headers, rows)
		},
	}
}

// usageTable lists the counts, the latest day first.
func usageTable(usage mcplocal.Usage) (headers []string, rows [][]string) {
	for day, tools := range usage {
		for tool, counts := range tools {
			kinds := make([]string, 0, len(counts.Failed))
			for kind, n := range counts.Failed {
				kinds = append(kinds, fmt.Sprintf("%s %d", kind, n))
			}
			slices.Sort(kinds)
			rows = append(rows, []string{day, tool, strconv.Itoa(counts.OK), strings.Join(kinds, ", ")})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i][0] != rows[j][0] {
			return rows[i][0] > rows[j][0]
		}
		return rows[i][1] < rows[j][1]
	})
	return []string{"DAY", "TOOL", "SUCCEEDED", "FAILED"}, rows
}
