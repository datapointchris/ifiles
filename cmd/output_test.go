package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Anyone who can write to the server picks the names in it, and a terminal obeys
// an escape sequence inside one. Each command here prints a name by a different
// route: a plain line, a table cell and a completion candidate.
func TestAServerNameReachesTheTerminalWithoutItsControlSequences(t *testing.T) {
	listing, err := json.Marshal(map[string]any{
		"path": "/", "name": "/", "type": "directory",
		"files": []map[string]any{
			{"name": "a\x1b]52;c;cm0gLXJm\x07\x1b[2J\u009bb.txt", "type": "text/plain", "size": 2048},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(listing)
	}))
	defer server.Close()
	// Every test shares one command tree. A flag keeps its value in it, and a
	// command keeps its first context, which an ended test has canceled.
	t.Cleanup(func() { lsLong = false })
	listCmd.SetContext(context.Background())

	for _, args := range [][]string{
		{"list", "/"},
		{"list", "/", "--long"},
		{"__complete", "download", "/"},
	} {
		printed := completeThroughRootCmd(t, server.URL, args...)
		if !strings.Contains(printed, "ab.txt") || strings.ContainsAny(printed, "\x1b\x07\u009b") {
			t.Errorf("%q printed %q, want the name ab.txt and no control sequence", args, printed)
		}
	}
}
