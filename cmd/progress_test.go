package cmd

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestProgressStyleIsOffForAWriterThatIsNotAFile(t *testing.T) {
	t.Parallel()

	cmd := &cobra.Command{}
	cmd.SetErr(&bytes.Buffer{})

	if got := progressStyleFor(cmd); got != progressOff {
		t.Errorf("progressStyleFor() = %v, want progressOff", got)
	}
}

func TestProgressStyleIsLinesWhenStderrIsAPipe(t *testing.T) {
	t.Parallel()

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() returned error: %v", err)
	}
	defer func() { _ = read.Close() }()
	defer func() { _ = write.Close() }()

	cmd := &cobra.Command{}
	cmd.SetErr(write)

	// The case a bar cannot serve: nothing redraws a pipe, so the alternative to
	// a line stream is silence for the length of the transfer.
	if got := progressStyleFor(cmd); got != progressLines {
		t.Errorf("progressStyleFor() = %v, want progressLines", got)
	}
}

func TestProgressLinesArePacedByTheirOwnInterval(t *testing.T) {
	t.Parallel()

	out := &bytes.Buffer{}
	bar := newProgress(out, "bundle.tar.gz", 1000, progressLines)

	for sent := int64(100); sent <= 500; sent += 100 {
		// Each Set is past the tick throttle, so only the line interval is left to
		// hold anything back.
		bar.lastAt = time.Now().Add(-progressInterval)
		bar.Set(sent)
	}

	if got := strings.Count(out.String(), "\n"); got != 1 {
		t.Errorf("wrote %d line(s) inside one interval, want 1", got)
	}
}

func TestProgressDoneReportsTheFinalReadingWhateverTheCadence(t *testing.T) {
	t.Parallel()

	out := &bytes.Buffer{}
	bar := newProgress(out, "bundle.tar.gz", 1000, progressLines)
	bar.lastLineAt = time.Now()

	// This Set lands between two ticks, so it draws nothing. The count it
	// reports still has to reach the reading Done draws, or the transfer stops
	// short of its own total and the last thing on screen reads as a stall.
	bar.Set(1000)
	bar.Done()

	if bar.done != bar.total {
		t.Errorf("done = %d after the last Set, want the total %d", bar.done, bar.total)
	}
	if got := strings.Count(out.String(), "\n"); got != 1 {
		t.Errorf("Done() wrote %d line(s), want 1", got)
	}
}
