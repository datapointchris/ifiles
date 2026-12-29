package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/datapointchris/gotermboard/terminalcontrol"
	"github.com/spf13/cobra"
)

// displayTime is how every command prints a time for a person: in this
// machine's zone, to the minute, with the zone's abbreviation, as
// "2026-12-29 10:40 EST". The times are when a file changed and when a token or
// a link expires, so seconds are noise and a full RFC 3339 stamp costs a column
// that a path could have used. The abbreviation stays, because a bare clock time
// reads as the reader's own zone even when it is not. Every view calls this one
// function, so no two of them read differently.
func displayTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04 MST")
}

// writef writes text for a person to read, without its terminal control
// sequences. A file's name and a server's error message are whatever someone else
// typed, and a terminal obeys an escape sequence in either: it can recolor, retitle
// or clear the screen, or write to the clipboard. Newlines and tabs pass through.
//
// The write error is discarded deliberately: a failed write to stdout or stderr
// cannot be reported anywhere, because the stream that would carry the report is
// the one that failed. Doing it here keeps the explicit discard in one place
// instead of at every call site.
func writef(w io.Writer, format string, args ...any) {
	_, _ = io.WriteString(w, terminalcontrol.Strip(fmt.Sprintf(format, args...)))
}

// oneLine is text without control sequences, newlines or tabs, for a place where
// a newline would start another row and a tab another column.
func oneLine(text string) string {
	return strings.NewReplacer("\n", "", "\t", "").Replace(terminalcontrol.Strip(text))
}

// outf writes machine-consumable output to stdout and nothing else, so a caller
// parsing it never has to filter diagnostics out of the stream.
func outf(cmd *cobra.Command, format string, args ...any) {
	writef(cmd.OutOrStdout(), format+"\n", args...)
}

// infof writes progress, confirmations, and warnings to stderr.
func infof(cmd *cobra.Command, format string, args ...any) {
	writef(cmd.ErrOrStderr(), format+"\n", args...)
}

func emitJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
