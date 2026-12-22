package cmd

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// A wrapped path or URL is still what the reader types or pastes next, so
// wrapping may add line breaks and may not change a character.
func TestAWrappedCellJoinsBackIntoItsText(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"",
		"/photos/2026/summer in the mountains/IMG_0001.cr2",
		"two  spaces and a trailing one ",
		"https://files.example.com/public/share/Zm9vYmFyYmF6cXV4",
		"фотографии/лето в горах/снимок.jpg",
	} {
		lines := wrapCell(text, 12)
		if joined := strings.Join(lines, ""); joined != text {
			t.Errorf("wrapCell(%q) joins back into %q", text, joined)
		}
		for _, line := range lines {
			if n := utf8.RuneCountInString(line); n > 12 {
				t.Errorf("wrapCell(%q) gave a line %d wide, want at most 12: %q", text, n, line)
			}
		}
	}
}
