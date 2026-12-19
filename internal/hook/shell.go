package hook

import "strings"

// commands splits a shell script into simple commands, each a list of words.
// It reads enough of the syntax to tell a command from text that only names
// one: quotes, comments, heredocs and command substitutions.
func commands(script string) [][]string {
	s := &scanner{script: script}
	// Each step leaves s.i on the last byte that it read.
	for ; s.i < len(s.script); s.i++ {
		if !s.quoting(s.script[s.i]) {
			s.plain(s.script[s.i])
		}
	}
	s.endCommand()
	return s.all
}

// scanner holds what commands read so far.
type scanner struct {
	script   string
	i        int
	all      [][]string
	words    []string
	word     strings.Builder
	quoted   bool // the word had quotes, so it can be empty
	heredocs []string
}

// next is the byte after the current one, or 0.
func (s *scanner) next() byte {
	if s.i+1 < len(s.script) {
		return s.script[s.i+1]
	}
	return 0
}

// quoting reads quotes, escapes and command substitutions. It returns false if
// c starts none of them.
func (s *scanner) quoting(c byte) bool {
	switch {
	case c == '\'':
		s.singleQuoted()
	case c == '"':
		s.doubleQuoted()
	case c == '\\' && s.next() == '\n':
		s.i++
	case c == '\\' && s.next() != 0:
		s.i++
		s.word.WriteByte(s.script[s.i])
	case c == '$' && s.next() == '(':
		s.substitution(s.i+2, ')')
	case c == '`':
		s.substitution(s.i+1, '`')
	default:
		return false
	}
	return true
}

// plain reads a byte that is not part of quoting.
func (s *scanner) plain(c byte) {
	switch {
	case c == '#' && s.word.Len() == 0 && !s.quoted:
		s.comment()
	case c == '<' && s.next() == '<' && !strings.HasPrefix(s.script[s.i:], "<<<"):
		s.heredoc()
	case c == '\n':
		s.endCommand()
		s.skipHeredocs()
	case strings.IndexByte(";&|()", c) >= 0:
		s.endCommand()
	case c == ' ' || c == '\t':
		s.endWord()
	default:
		s.word.WriteByte(c)
	}
}

func (s *scanner) endWord() {
	if s.word.Len() > 0 || s.quoted {
		s.words = append(s.words, s.word.String())
	}
	s.word.Reset()
	s.quoted = false
}

func (s *scanner) endCommand() {
	s.endWord()
	if len(s.words) > 0 {
		s.all = append(s.all, s.words)
	}
	s.words = nil
}

func (s *scanner) singleQuoted() {
	end := strings.IndexByte(s.script[s.i+1:], '\'')
	if end < 0 {
		end = len(s.script) - s.i - 1
	}
	s.word.WriteString(s.script[s.i+1 : s.i+1+end])
	s.quoted = true
	s.i += end + 1
}

// doubleQuoted reads to the closing quote. Substitutions run inside it.
func (s *scanner) doubleQuoted() {
	s.quoted = true
	for s.i++; s.i < len(s.script) && s.script[s.i] != '"'; s.i++ {
		switch c := s.script[s.i]; {
		case c == '\\' && s.i+1 < len(s.script):
			s.i++
			s.word.WriteByte(s.script[s.i])
		case c == '$' && s.next() == '(':
			s.substitution(s.i+2, ')')
		case c == '`':
			s.substitution(s.i+1, '`')
		default:
			s.word.WriteByte(c)
		}
	}
}

// substitution reads the commands from start, the byte after "$(" or "`", to
// the closing byte.
func (s *scanner) substitution(start int, closing byte) {
	depth := 0
	for j := start; j < len(s.script); j++ {
		switch s.script[j] {
		case closing:
			if depth == 0 {
				s.all = append(s.all, commands(s.script[start:j])...)
				s.i = j
				return
			}
			depth--
		case '(':
			depth++
		}
	}
	s.all = append(s.all, commands(s.script[start:])...)
	s.i = len(s.script)
}

func (s *scanner) comment() {
	for s.i+1 < len(s.script) && s.script[s.i+1] != '\n' {
		s.i++
	}
}

// heredoc reads "<<" and the delimiter. The body starts at the next line.
func (s *scanner) heredoc() {
	s.endWord()
	rest := strings.TrimLeft(s.script[s.i+2:], "- \t")
	end := strings.IndexAny(rest, " \t\n;&|")
	if end < 0 {
		end = len(rest)
	}
	s.heredocs = append(s.heredocs, strings.Trim(rest[:end], `'"\`))
	s.i = len(s.script) - len(rest) + end - 1
}

// skipHeredocs passes over the bodies, which are data and not commands.
func (s *scanner) skipHeredocs() {
	for _, delimiter := range s.heredocs {
		for s.i+1 < len(s.script) {
			line, _, _ := strings.Cut(s.script[s.i+1:], "\n")
			s.i += len(line) + 1
			if strings.TrimSpace(line) == delimiter {
				break
			}
		}
	}
	s.heredocs = nil
}
