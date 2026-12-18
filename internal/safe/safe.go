// Package safe makes text that other people control fit for one output line.
package safe

import (
	"strings"
	"unicode"
)

// Line removes characters that could start a new line, hide text or end a
// quoted value, and cuts the result to limit characters.
func Line(s string, limit int) string {
	clean := []rune(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsGraphic(r) || r == '"':
			return -1
		}
		return r
	}, s))
	if len(clean) > limit {
		clean = clean[:limit]
	}
	return string(clean)
}
