package banner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPlainTextHasNoEscapeCode(t *testing.T) {
	text := Text(false)
	if strings.ContainsRune(text, 0x1b) {
		t.Fatal("the plain banner holds an escape code")
	}
	checkLayout(t, text)
}

func TestColoredText(t *testing.T) {
	text := Text(true)
	if !strings.Contains(text, "\x1b[") {
		t.Fatal("the coloured banner holds no colour")
	}
	checkLayout(t, visibleText(text))
}

// checkLayout checks the visible banner: 16 lines, no blank line at the end, the captions
// on lines 8 and 9, four spaces after the 28 columns of the logo.
func checkLayout(t *testing.T, visible string) {
	t.Helper()
	if !strings.HasSuffix(visible, "\n") || strings.HasSuffix(visible, "\n\n") {
		t.Errorf("the banner must end with one newline: %q", visible[max(len(visible)-40, 0):])
	}
	lines := strings.Split(strings.TrimSuffix(visible, "\n"), "\n")
	if len(lines) != 16 {
		t.Fatalf("%d lines, want 16", len(lines))
	}
	for number, caption := range map[int]string{8: "Local Registry", 9: "Self-hosted registry"} {
		line := lines[number-1]
		drawing, rest, found := strings.Cut(line, "    "+caption)
		if !found || rest != "" || utf8.RuneCountInString(drawing) != drawingWidth {
			t.Errorf("line %d = %q: want the logo on %d columns, then 4 spaces and %q", number, line, drawingWidth, caption)
		}
	}
	for number, line := range lines {
		if number != 7 && number != 8 && utf8.RuneCountInString(line) > drawingWidth {
			t.Errorf("line %d is wider than the logo: %q", number+1, line)
		}
	}
}

func TestColorWanted(t *testing.T) {
	cases := []struct {
		name          string
		isTerminal    bool
		noColor, term string
		want          bool
	}{
		{"terminal", true, "", "xterm-256color", true},
		{"terminal without TERM", true, "", "", true},
		{"not a terminal (docker logs, file, pipe)", false, "", "xterm-256color", false},
		{"NO_COLOR set", true, "1", "xterm-256color", false},
		{"TERM dumb", true, "", "dumb", false},
	}
	for _, tc := range cases {
		if got := colorWanted(tc.isTerminal, tc.noColor, tc.term); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestUseColorOnAFile checks that output redirected to a file gets the plain banner.
func TestUseColorOnAFile(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	file, err := os.Create(filepath.Join(t.TempDir(), "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if UseColor(file) {
		t.Error("colours on a file")
	}
}
