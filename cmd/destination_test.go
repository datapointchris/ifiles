package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// upload, move and copy each ask the server whether the destination is a
// directory. A not-found makes it the new name. Any other failure leaves that
// unknown, so nothing may be written.
func TestAWriteWaitsForAnAnswerAboutItsDestination(t *testing.T) {
	const destination = "/media"
	status, writes := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet:
			writes++
		case r.URL.Query().Get("path") == destination:
			w.WriteHeader(status)
		}
	}))
	defer server.Close()

	for _, home := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(home, t.TempDir())
	}
	t.Setenv("IFILES_URL", server.URL)
	t.Setenv("IFILES_SOURCE", "files")
	t.Setenv("IFILES_TOKEN", "test-token")
	// Cobra keeps the first context a command ran with, which may be that of a
	// test that has ended, and so canceled.
	for _, command := range []*cobra.Command{uploadCmd, moveCmd, copyCmd} {
		command.SetContext(context.Background())
	}

	local := filepath.Join(t.TempDir(), "video.mkv")
	if err := os.WriteFile(local, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"upload", local, destination},
		{"move", "/inbox/video.mkv", destination},
		{"copy", "/inbox/video.mkv", destination},
	} {
		status, writes = http.StatusBadGateway, 0
		if err := runLine(t, args...); err == nil || writes != 0 {
			t.Errorf("%s with no answer about the destination made %d writes and returned %v, want none and an error",
				args[0], writes, err)
		}
		status, writes = http.StatusNotFound, 0
		if err := runLine(t, args...); err != nil || writes != 1 {
			t.Errorf("%s to a new name made %d writes and returned %v, want one and no error", args[0], writes, err)
		}
	}
}
