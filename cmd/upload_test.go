package cmd

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A finished file has no resume record, so on a re-run the server refuses it as
// already there. That refusal must not keep the walk from the interrupted file
// or from the ones after it, and a run that left a file alone must still fail.
func TestRerunningATreeUploadResumesPastTheFilesAlreadyThere(t *testing.T) {
	const chunk = 1024
	local := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(local, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := map[string][]byte{
		"/backup/tree/a.bin": bytes.Repeat([]byte("a"), 10),
		"/backup/tree/b.bin": bytes.Repeat([]byte("b"), 2*chunk),
		"/backup/tree/c.bin": bytes.Repeat([]byte("c"), 10),
	}
	for remote, content := range contents {
		if err := os.WriteFile(filepath.Join(local, filepath.Base(remote)), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	interrupted := true
	partial := map[string][]byte{}
	finished := map[string][]byte{}
	var resumedAt []int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("isDir") == "true" {
			return
		}
		remote := query.Get("path")
		if _, exists := finished[remote]; exists && query.Get("override") != "true" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		offset, _ := strconv.ParseInt(r.Header.Get("X-File-Chunk-Offset"), 10, 64)
		total, _ := strconv.Atoi(r.Header.Get("X-File-Total-Size"))
		if interrupted && offset > 0 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if !interrupted && remote == "/backup/tree/b.bin" {
			resumedAt = append(resumedAt, offset)
		}
		body, _ := io.ReadAll(r.Body)
		partial[remote] = append(partial[remote][:offset:offset], body...)
		if len(partial[remote]) >= total {
			finished[remote] = partial[remote]
		}
	}))
	defer server.Close()

	for _, home := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(home, t.TempDir())
	}
	t.Setenv("IFILES_URL", server.URL)
	t.Setenv("IFILES_SOURCE", "files")
	t.Setenv("IFILES_TOKEN", "test-token")
	t.Setenv("IFILES_CHUNK_SIZE", strconv.Itoa(chunk))
	// Cobra keeps the first context a command ran with, which may be that of a
	// test that has ended, and so canceled.
	uploadCmd.SetContext(context.Background())

	err := runLine(t, "upload", local, "/backup")
	if err == nil {
		t.Fatal("the interrupted run succeeded, so there is nothing to resume")
	}
	if len(finished) != 1 {
		t.Fatalf("the interrupted run finished %d files, want a.bin alone: %v", len(finished), err)
	}

	interrupted = false
	if err := runLine(t, "upload", local, "/backup"); err == nil {
		t.Error("a run that left a.bin alone succeeded, want an error")
	}
	for remote, want := range contents {
		if !bytes.Equal(finished[remote], want) {
			t.Errorf("%s holds %d bytes after the re-run, want its %d", remote, len(finished[remote]), len(want))
		}
	}
	if len(resumedAt) != 1 || resumedAt[0] != chunk {
		t.Errorf("b.bin was sent from offsets %v, want only %d", resumedAt, chunk)
	}
}
