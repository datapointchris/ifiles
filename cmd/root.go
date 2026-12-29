package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/datapointchris/goclikit"
	"github.com/datapointchris/goselfupdate/autoupdate"
	"github.com/datapointchris/gotermstyle/cobrahelp"
	"github.com/spf13/cobra"

	"github.com/datapointchris/ifiles/auth"
	"github.com/datapointchris/ifiles/config"
	"github.com/datapointchris/ifiles/filebrowser"
)

var (
	configPath string
	sourceFlag string
	noInput    bool

	// A negative here reaches the same unbounded branch zero does, so a caller
	// who typed one gets an answer they did not ask for and no sign of it.
	// Zero is not a stolen value: a transfer window of no seconds fails on
	// arrival, so nobody can mean it.
	timeoutFlag = countFlag{noun: "seconds"}
)

// goclikit.AsNamespace marks the root as a command that only groups the verbs
// below it. So `ifiles help nosuch` is refused as an unknown command with exit 2,
// as `ifiles nosuch` is, rather than answered with the root's help at exit 0.
var rootCmd = goclikit.AsNamespace(&cobra.Command{
	Use:   "ifiles",
	Short: "Move files in and out of a FileBrowser Quantum server from the terminal",
	Long: `ifiles is a client for a FileBrowser Quantum server.

Commands follow the shape: ifiles VERB PATH, and the verb says what it does in
plain words — upload, download, list, read, copy, move, delete. Nothing here
requires remembering which of get and put goes which way.

One rule: the remote path comes first for a download and second for an upload.
"ifiles download REMOTE [LOCAL]" pulls, "ifiles upload LOCAL [REMOTE]" pushes,
so the argument nearest the verb is always the thing being read.

Start with "ifiles auth login https://files.example.com", once per server, and
paste a token minted in the web UI. Then find a path with list or search, and act
on it with download, read or upload. Use search when you know a file's name but
not where it lives, and list when you know the directory. Use read to pipe a
file into another command, and download to keep it on disk.

Remote paths are absolute from the source root, and the source, server, and
chunk size are inferred from config rather than typed. Every level is
self-documenting: run any partial command with no arguments or --help to see
what comes next.

A command exits 2 for a mistake in what was typed, which only a different command
line can fix, and 1 for any other failure.`,
	Example: `  ifiles list /photos                 what is in a remote directory
  ifiles download /photos/raw.cr2     fetch one file into the current directory
  ifiles upload video.mkv /media      send one, chunked under a proxy's body cap
  ifiles read /notes/todo.md          print a file's contents, for piping
  ifiles search invoice               find a file without opening the browser`,
	SilenceErrors: true,
	SilenceUsage:  true,
})

// Execute runs the command line in os.Args and exits the process: 0 on success,
// 2 for a command line that was wrong, 1 for a run that failed.
func Execute() {
	// os.Exit lives here alone so run() can use defer, which os.Exit skips.
	os.Exit(run())
}

func run() int {
	// Interrupts have to arrive as a context cancellation rather than as a process
	// kill, because an upload's cleanup is a network call: the server is told to
	// keep the partial file, and only then is the transfer aborted. A default
	// SIGINT would skip that and throw away the progress.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := execute(ctx, autoupdate.Config{Update: updateConfig()}); err != nil {
		if !errors.Is(err, goclikit.ErrReported) {
			writef(os.Stderr, "%v\n", err)
		}
		// 2 says the command line was wrong rather than the run, which is the
		// only failure a caller should retry with different arguments.
		if errors.Is(err, goclikit.ErrUsage) {
			return 2
		}
		return 1
	}
	return 0
}

// execute runs the command line without run's signal handling or exit code, so
// a test can drive it with the version check suppressed.
func execute(ctx context.Context, autoConfig autoupdate.Config) error {
	return explainRefusal(goclikit.Execute(ctx, rootCmd, autoConfig, goclikit.WithNotFound(notFound)))
}

// explainRefusal rewords the two refusals every request can meet, a rejected
// token and a source the server does not have, into what fixes each. It sits
// around the whole run so a command added later gets both without asking. Every
// other error passes through untouched.
func explainRefusal(err error) error {
	if filebrowser.IsUnauthorized(err) {
		return errors.New("the server rejected the token; mint a new one in the web UI under Settings, API tokens, then store it with `ifiles auth login`, or in IFILES_TOKEN where that is set")
	}
	if filebrowser.IsBadRequest(err) {
		if unknown := unknownSource(); unknown != nil {
			return unknown
		}
	}
	return err
}

// unknownSource asks the server for its sources and returns chooseSource's error
// when the one in use is not among them. A 400 has other causes too, such as a
// search query that is too short, so nil means the source is not the reason. A
// lookup that fails is nil as well, which leaves the first error to be read.
func unknownSource() error {
	client, cfg, err := newClient()
	if err != nil {
		return nil
	}
	ctx, cancel := commandContext(rootCmd)
	defer cancel()

	sources, err := client.Sources(ctx)
	if err != nil {
		return nil
	}
	return chooseSource(cfg, sources)
}

// Command groups keep help readable as verbs accumulate, and separating reading
// from acting puts the destructive half in one visible block.
const (
	groupRead = "read"
	groupAct  = "act"
	groupAuth = "auth"
	groupTool = "tool"
)

func init() {
	// Cobra offers a command once when the typed word is within this distance of
	// its name or is a prefix of it, and again for every SuggestFor entry equal to
	// that word — the same name twice under "Did you mean this?" when both reach
	// it. So SuggestFor carries only the words the distance guess misses, and the
	// distance is pinned here rather than left to cobra's default, because that
	// default is what decides which words those are.
	rootCmd.SuggestionsMinimumDistance = 2

	rootCmd.AddGroup(
		&cobra.Group{ID: groupRead, Title: "Reading"},
		&cobra.Group{ID: groupAct, Title: "Acting"},
		&cobra.Group{ID: groupAuth, Title: "Server and access"},
		&cobra.Group{ID: groupTool, Title: "Managing ifiles itself"},
	)
	update := goclikit.UpdateCommand(updateConfig())
	update.GroupID = groupTool
	// Each group runs in the order a session reaches for its verbs, as the
	// examples above do: look before fetching, create before rearranging, and
	// delete last.
	rootCmd.AddCommand(
		listCmd, downloadCmd, readCmd, searchCmd,
		uploadCmd, mkdirCmd, copyCmd, moveCmd, deleteCmd,
		authCmd, sourcesCmd, sharesCmd,
		update, versionCmd,
	)
	cobrahelp.Install(rootCmd)

	registerSharedFlags()
}

// registerSharedFlags puts each flag that several commands read on exactly the
// commands that read it. Declared on the root instead, a flag would be listed
// and accepted by version, help and completion too, which never read it, so a
// caller would see it take no effect and no error.
//
// --config is read wherever the config is loaded. --source overrides the
// configured source and --timeout bounds the requests, and every command that
// talks to the server reads both. auth logout loads the config to find the
// server, and sends no request. --no-input is read where a prompt can appear.
func registerSharedFlags() {
	serverCommands := []*cobra.Command{
		listCmd, downloadCmd, readCmd, searchCmd,
		uploadCmd, mkdirCmd, copyCmd, moveCmd, deleteCmd,
		sourcesCmd, sharesCreateCmd, sharesListCmd, sharesDeleteCmd,
		authLoginCmd, authStatusCmd,
	}
	for _, command := range append(slices.Clone(serverCommands), authLogoutCmd) {
		command.Flags().StringVarP(&configPath, "config", "c", "", "path to config file (default is $XDG_CONFIG_HOME/ifiles/config.toml)")
	}
	for _, command := range serverCommands {
		flags := command.Flags()
		flags.StringVar(&sourceFlag, "source", "", "Quantum source to address (default is the configured source)")
		flags.Var(&timeoutFlag, "timeout", "Seconds to allow the command's requests (0 for no limit)")
		mustCompleteFlag(command, "source", completeSources)
	}
	for _, command := range []*cobra.Command{deleteCmd, authLoginCmd, sharesCreateCmd} {
		command.Flags().BoolVar(&noInput, "no-input", false, "never prompt; delete needs --force, and a token or password comes on stdin")
	}
}

// loadConfig reads the config, honoring --source as an override of the stored
// source name.
func loadConfig() (*config.Config, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	if sourceFlag != "" {
		cfg.Source = sourceFlag
	}
	return cfg, nil
}

// newClient builds an authenticated client. The token comes from the token store
// keyed by server URL, so the config file never holds a secret.
func newClient() (*filebrowser.Client, *config.Config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, nil, err
	}
	url, err := cfg.RequireURL()
	if err != nil {
		return nil, nil, err
	}
	token, _, err := auth.NewTokenStore().Load(url)
	if err != nil {
		return nil, nil, err
	}

	client, err := clientFor(cfg, url, token)
	if err != nil {
		return nil, nil, err
	}
	return client, cfg, nil
}

// clientFor builds a client for url from cfg's source and opt-in, and words a
// refusal to send the token over plain http as what to change in which file.
func clientFor(cfg *config.Config, url, token string) (*filebrowser.Client, error) {
	client, err := filebrowser.New(filebrowser.Options{
		BaseURL:                url,
		Token:                  token,
		Source:                 cfg.Source,
		SendTokenOverPlainHTTP: cfg.SendTokenOverPlainHTTP,
	})
	if errors.Is(err, filebrowser.ErrTokenOverPlainHTTP) {
		return nil, fmt.Errorf("%w; use an https url, or set send_token_over_plain_http = true beside url in %s to send it anyway", err, cfg.Path())
	}
	return client, err
}

// commandContext bounds a command with --timeout when one was given. Transfers
// are otherwise unbounded on purpose: a multi-gigabyte upload legitimately
// outlives any default anyone would pick.
func commandContext(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	if timeoutFlag.count == 0 {
		return cmd.Context(), func() {}
	}
	return context.WithTimeout(cmd.Context(), time.Duration(timeoutFlag.count)*time.Second)
}
