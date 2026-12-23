package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// readAllStdin drains stdin. It is readSecret's non-interactive path, taken when
// stdin was requested or there is no terminal to prompt on.
func readAllStdin() (string, error) {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// secretPrompt is the wording around one hidden read. The mechanics are the same
// for every secret this tool takes; only what to call it and what to suggest when
// it is absent differ.
type secretPrompt struct {
	// Lead is shown above the prompt on a terminal, and says where the value comes
	// from. It may be empty.
	Lead string
	// Label is the prompt itself, written without a newline.
	Label string
	// Missing is the error when nothing arrives through either channel.
	Missing string
	// NoInput is the error when --no-input rules out the prompt a terminal would
	// get, and names the way to supply the value instead.
	NoInput string
}

// secretSource says where the caller asked readSecret to take the secret from.
type secretSource bool

const (
	// promptOrPipe prompts on a terminal and reads stdin when there is none.
	// --no-input refuses the prompt and leaves the read alone.
	promptOrPipe secretSource = false
	// stdinRequested reads stdin even on a terminal, with or without --no-input.
	stdinRequested secretSource = true
)

// readSecret takes a secret from a hidden prompt, or from stdin when there is no
// terminal to prompt on.
//
// A prompt is only ever offered on a TTY. Prompting a non-interactive caller
// blocks on a stdin that never closes, leaving it with no output and no exit
// code — the one failure mode a caller cannot recover from.
func readSecret(cmd *cobra.Command, prompt secretPrompt, source secretSource) (string, error) {
	stdin := int(os.Stdin.Fd())
	if source == stdinRequested || !term.IsTerminal(stdin) {
		data, err := readAllStdin()
		if err != nil {
			return "", err
		}
		secret := strings.TrimSpace(data)
		if secret == "" {
			return "", fmt.Errorf("%s", prompt.Missing)
		}
		return secret, nil
	}
	if noInput {
		return "", fmt.Errorf("%s", prompt.NoInput)
	}

	if prompt.Lead != "" {
		infof(cmd, "%s", prompt.Lead)
	}
	writef(cmd.ErrOrStderr(), "%s", prompt.Label)
	raw, err := term.ReadPassword(stdin)
	writef(cmd.ErrOrStderr(), "\n")
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(string(raw))
	if secret == "" {
		return "", fmt.Errorf("%s", prompt.Missing)
	}
	return secret, nil
}
