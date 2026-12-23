package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// --no-input rules out a prompt, not a pipe. A script passing it still hands the
// password over on stdin, which is the one way to give it without a terminal.
func TestAPipedPasswordIsReadUnderNoInput(t *testing.T) {
	var sent struct {
		Password string `json:"password"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("IFILES_URL", server.URL)
	t.Setenv("IFILES_SOURCE", "files")
	t.Setenv("IFILES_TOKEN", "test-token")

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := write.WriteString("hunter2\n"); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	original := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = original
		_ = read.Close()
		noInput, sharePassword = false, false
	})
	// Cobra keeps the first context a command ran with, which may be that of a
	// test that has ended, and so canceled.
	sharesCreateCmd.SetContext(context.Background())

	if err := runLine(t, "shares", "create", "/docs/contract.pdf", "--password", "--no-input"); err != nil {
		t.Fatalf("a piped password under --no-input was refused: %v", err)
	}
	if sent.Password != "hunter2" {
		t.Errorf("the server was sent the password %q, want the piped one", sent.Password)
	}
}
