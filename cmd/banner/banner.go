// Package banner draws the logo the server prints when it starts: in colours on a terminal,
// in plain text everywhere else (docker logs, a file, a pipe).
package banner

import (
	_ "embed"
	"os"
	"strings"
	"unicode/utf8"
)

// plainDrawing is the logo without any escape code.
//
//go:embed banner.txt
var plainDrawing string

// colorDrawing is the logo with ANSI 256-colour codes; each line ends with a reset.
//
//go:embed banner-color.ans
var colorDrawing string

const (
	// drawingWidth is the width of the logo, in columns: the captions start after it.
	drawingWidth = 28
	// captionGap separates the logo from its captions.
	captionGap = "    "
)

// captions are the words written right of the logo, by line number (from 1).
var captions = map[int]string{
	8: "Local Registry",
	9: "Self-hosted registry",
}

// Text returns the banner, ending with a newline: the coloured logo when color is true, the
// plain one otherwise, with the captions on their right. Blank lines at the end of the
// drawing are left out, so the caller decides the spacing that follows.
func Text(color bool) string {
	drawing := plainDrawing
	if color {
		drawing = colorDrawing
	}
	lines := strings.Split(strings.TrimRight(drawing, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(visibleText(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	var banner strings.Builder
	for index, line := range lines {
		banner.WriteString(line)
		if caption, found := captions[index+1]; found {
			padding := max(drawingWidth-utf8.RuneCountInString(visibleText(line)), 0)
			banner.WriteString(strings.Repeat(" ", padding) + captionGap + caption)
		}
		banner.WriteString("\n")
	}
	return banner.String()
}

// UseColor reports whether the banner may be printed in colours on output: it is a terminal,
// NO_COLOR is unset or empty (https://no-color.org), and TERM is not dumb.
func UseColor(output *os.File) bool {
	info, err := output.Stat()
	isTerminal := err == nil && info.Mode()&os.ModeCharDevice != 0
	return colorWanted(isTerminal, os.Getenv("NO_COLOR"), os.Getenv("TERM"))
}

// colorWanted is the rule of UseColor, apart from the system.
func colorWanted(isTerminal bool, noColor, term string) bool {
	return isTerminal && noColor == "" && term != "dumb"
}

// visibleText returns line without its ANSI escape sequences (ESC [ … letter): what the
// terminal shows.
func visibleText(line string) string {
	var visible strings.Builder
	for index := 0; index < len(line); index++ {
		if line[index] == 0x1b && index+1 < len(line) && line[index+1] == '[' {
			index += 2
			for index < len(line) && (line[index] < 0x40 || line[index] > 0x7e) {
				index++
			}
			continue
		}
		visible.WriteByte(line[index])
	}
	return visible.String()
}
