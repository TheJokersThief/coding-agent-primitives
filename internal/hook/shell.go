package hook

import "strings"

// commands splits a shell script into simple commands, each a list of words.
// It reads enough of the syntax to tell a command from text that only names
// one: quotes, comments, heredocs and command substitutions.
func commands(script string) [][]string {
	var all [][]string
	var words []string
	var word strings.Builder
	var heredocs []string
	quoted := false // the word had quotes, so it can be empty

	endWord := func() {
		if word.Len() > 0 || quoted {
			words = append(words, word.String())
		}
		word.Reset()
		quoted = false
	}
	endCommand := func() {
		endWord()
		if len(words) > 0 {
			all = append(all, words)
		}
		words = nil
	}
	// substitution reads from the character after "$(" or "`".
	substitution := func(i int, closing byte) int {
		depth := 0
		for j := i; j < len(script); j++ {
			switch script[j] {
			case closing:
				if depth == 0 {
					all = append(all, commands(script[i:j])...)
					return j
				}
				depth--
			case '(':
				depth++
			}
		}
		all = append(all, commands(script[i:])...)
		return len(script)
	}

	for i := 0; i < len(script); i++ {
		c := script[i]
		next := byte(0)
		if i+1 < len(script) {
			next = script[i+1]
		}
		switch {
		case c == '\'':
			end := strings.IndexByte(script[i+1:], '\'')
			if end < 0 {
				end = len(script) - i - 1
			}
			word.WriteString(script[i+1 : i+1+end])
			quoted = true
			i += end + 1
		case c == '"':
			quoted = true
			for i++; i < len(script) && script[i] != '"'; i++ {
				switch {
				case script[i] == '\\' && i+1 < len(script):
					i++
					word.WriteByte(script[i])
				case script[i] == '$' && i+1 < len(script) && script[i+1] == '(':
					i = substitution(i+2, ')')
				case script[i] == '`':
					i = substitution(i+1, '`')
				default:
					word.WriteByte(script[i])
				}
			}
		case c == '\\' && next == '\n':
			i++
		case c == '\\' && next != 0:
			word.WriteByte(next)
			i++
		case c == '$' && next == '(':
			i = substitution(i+2, ')')
		case c == '`':
			i = substitution(i+1, '`')
		case c == '#' && word.Len() == 0 && !quoted:
			for i+1 < len(script) && script[i+1] != '\n' {
				i++
			}
		case c == '<' && next == '<' && !strings.HasPrefix(script[i:], "<<<"):
			endWord()
			rest := strings.TrimLeft(script[i+2:], "- \t")
			end := strings.IndexAny(rest, " \t\n;&|")
			if end < 0 {
				end = len(rest)
			}
			heredocs = append(heredocs, strings.Trim(rest[:end], `'"\`))
			i = len(script) - len(rest) + end - 1
		case c == '\n':
			endCommand()
			// The bodies of heredocs start here and are data, not commands.
			for _, delimiter := range heredocs {
				for i+1 < len(script) {
					line, _, _ := strings.Cut(script[i+1:], "\n")
					i += len(line) + 1
					if strings.TrimSpace(line) == delimiter {
						break
					}
				}
			}
			heredocs = nil
		case c == ';' || c == '&' || c == '|' || c == '(' || c == ')':
			endCommand()
		case c == ' ' || c == '\t':
			endWord()
		default:
			word.WriteByte(c)
		}
	}
	endCommand()
	return all
}
