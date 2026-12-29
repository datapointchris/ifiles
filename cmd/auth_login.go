package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/datapointchris/goclikit"
	"github.com/spf13/cobra"

	"github.com/datapointchris/ifiles/auth"
	"github.com/datapointchris/ifiles/config"
	"github.com/datapointchris/ifiles/filebrowser"
)

// errLoginNeedsURL is a first login run with no URL argument and none
// configured. config.ErrNoServerConfigured's remedy is "run `ifiles auth login
// <url>`", which reads as a loop to someone already running it, so this names
// the missing argument instead. Only RunE can refuse it, because whether the URL
// is needed depends on the config, so it carries the usage mark itself.
var errLoginNeedsURL = goclikit.UsageError(errors.New("give the server URL: `ifiles auth login https://files.example.com`"))

var authLoginCmd = &cobra.Command{
	Use:   "login [server-url] [-]",
	Short: "Store an API token for a server",
	Long: `Stores an API token and records the server URL.

Mint the token in the web UI first: Settings, then API tokens. The account needs
the "api" permission for that page to work — without it the page refuses, because
creating a token is itself an api-permissioned action.

The token is read from a hidden prompt, or from stdin when given "-", so it never
appears in shell history or in ps output. Login then calls the server to verify
it, and records the source name it finds, which every later command needs and
nobody should have to type.`,
	Example: `  ifiles auth login https://files.example.com
  ifiles auth login                                                re-authenticate the configured server
  pass show ifiles | ifiles auth login https://files.example.com -  read the token from stdin`,
	// Two positionals, because the server URL and the "-" that redirects the token
	// to stdin are independent: a first login from a script needs both.
	Args: atMostOneServerURL,
	// Neither a URL nor "-" is a local file name.
	ValidArgsFunction: cobra.NoFileCompletions,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		source := promptOrPipe
		for _, arg := range args {
			if arg == "-" {
				source = stdinRequested
				continue
			}
			cfg.URL = strings.TrimRight(arg, "/")
		}
		url := cfg.URL
		if url == "" {
			return errLoginNeedsURL
		}

		token, err := readToken(cmd, source, url)
		if err != nil {
			return err
		}

		client, err := clientFor(cfg, url, token)
		if err != nil {
			return err
		}

		ctx, cancel := commandContext(cmd)
		defer cancel()

		// Verify and discover in one call: /settings/sources is the only route that
		// both proves the token works and reveals a source name.
		sources, err := client.Sources(ctx)
		if err != nil {
			return loginError(url, err)
		}
		if len(sources) == 0 {
			return fmt.Errorf("%s reports no sources for this account", url)
		}

		if err := chooseSource(cfg, sources); err != nil {
			return err
		}
		store := auth.NewTokenStore()
		backend, err := store.Save(url, token)
		if err != nil {
			return fmt.Errorf("saving token: %w", err)
		}
		if err := cfg.Save(); err != nil {
			return err
		}

		infof(cmd, "Logged in to %s as source %q.", url, cfg.Source)
		if backend == auth.BackendFile {
			infof(cmd, "No OS keyring on this host, so the token is in %s at 0600 instead.", store.FilePath())
			infof(cmd, "If this host should have one, fix that and log in again to move the token into it.")
		}
		infof(cmd, "Config: %s", cfg.Path())
		return nil
	},
}

// atMostOneServerURL validates login's positionals. It is the command's Args, so
// a second URL is refused as a usage error, as any wrong argument count is.
func atMostOneServerURL(cmd *cobra.Command, args []string) error {
	urls := 0
	for _, arg := range args {
		if arg != "-" {
			urls++
		}
	}
	if urls > 1 {
		return errors.New("give at most one server URL")
	}
	return cobra.MaximumNArgs(2)(cmd, args)
}

// loginError names what the server said about the token, and gives the remedy
// only for the answer that proves it. A 401 is the token rejected, so minting a
// new one is the fix. A 403 means the server accepted the token and refused the
// action: with no message it is the permission middleware, and with one it is a
// handler explaining itself, whose sentence is the whole answer. Advice to mint a
// new token fits neither.
func loginError(url string, err error) error {
	if filebrowser.IsUnauthorized(err) {
		return fmt.Errorf("%s rejected the token; mint a new one in the web UI under Settings", url)
	}
	if filebrowser.IsMissingPermission(err) {
		return fmt.Errorf(`%s accepted the token and refused the request for a missing permission; API access needs the account's "api" permission, which an admin grants in the web UI under Settings, User Management`, url)
	}
	var apiErr *filebrowser.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden && apiErr.Message != "" {
		return fmt.Errorf("%s accepted the token and refused the request: %s", url, apiErr.Message)
	}
	return err
}

// chooseSource records which source later commands address. With one source the
// answer is not a question; with several, guessing would silently point every
// transfer at the wrong tree, so it asks for --source instead.
func chooseSource(cfg *config.Config, sources []filebrowser.Source) error {
	if cfg.Source != "" {
		for _, source := range sources {
			if source.Name == cfg.Source {
				return nil
			}
		}
		names := make([]string, 0, len(sources))
		for _, source := range sources {
			names = append(names, source.Name)
		}
		return fmt.Errorf("source %q does not exist on the server; available: %s", cfg.Source, strings.Join(names, ", "))
	}

	if len(sources) == 1 {
		cfg.Source = sources[0].Name
		return nil
	}

	names := make([]string, 0, len(sources))
	for _, source := range sources {
		names = append(names, source.Name)
	}
	return fmt.Errorf("server has %d sources; re-run with --source to pick one: %s", len(sources), strings.Join(names, ", "))
}

// readToken takes the token from stdin or a hidden prompt. url is the server
// the login is for, so the --no-input advice names it: on a machine with no
// configured server, a command that dropped it would fail as printed.
func readToken(cmd *cobra.Command, source secretSource, url string) (string, error) {
	return readSecret(cmd, secretPrompt{
		Lead:    "Paste the API token from the web UI (Settings, API tokens).",
		Label:   "Token: ",
		Missing: "no token given",
		NoInput: fmt.Sprintf("--no-input given; pass the token on stdin with `ifiles auth login %s -`", url),
	}, source)
}

func init() {
	authLoginCmd.Flags().SortFlags = false
}
