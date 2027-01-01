package ed2k

import (
	"strings"
	"unicode"
)

// Expr is a search expression as servers and Kad nodes receive it: words
// joined by AND, OR and NOT.
type Expr struct {
	Op    byte // 'a' and, 'o' or, 'n' and not, 'w' words, 't' a term on something other than the name
	L, R  *Expr
	Words []string
}

// NameWords splits a name into its words, in lower case, the way servers
// and Kad nodes index it.
func NameWords(name string) []string {
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// ParseExpr reads a search expression. It returns nil when the data is not
// one.
func ParseExpr(r *Reader) *Expr { return parseExpr(r, 0) }

func parseExpr(r *Reader, depth int) *Expr {
	if depth > 24 || r.Err != nil || r.Len() == 0 {
		return nil
	}
	switch r.U8() {
	case 0x00:
		op, ok := map[byte]byte{0: 'a', 1: 'o', 2: 'n'}[r.U8()]
		l := parseExpr(r, depth+1)
		rt := parseExpr(r, depth+1)
		if !ok || l == nil || rt == nil {
			return nil
		}
		return &Expr{Op: op, L: l, R: rt}
	case 0x01:
		text := r.Str()
		if r.Err != nil {
			return nil
		}
		return &Expr{Op: 'w', Words: NameWords(text)}
	case 0x02: // a text tag: value, then the tag's name
		r.Str()
		r.Bytes(int(r.U16()))
	case 0x03: // a number tag: value, comparison, name
		r.U32()
		r.U8()
		r.Bytes(int(r.U16()))
	case 0x08:
		r.U64()
		r.U8()
		r.Bytes(int(r.U16()))
	default:
		return nil
	}
	if r.Err != nil {
		return nil
	}
	return &Expr{Op: 't'}
}

// Match says whether a name made of these words satisfies the expression.
// Terms on size, type and the like are taken as satisfied.
func (e *Expr) Match(words map[string]bool) bool {
	switch e.Op {
	case 'a':
		return e.L.Match(words) && e.R.Match(words)
	case 'o':
		return e.L.Match(words) || e.R.Match(words)
	case 'n':
		return e.L.Match(words) && !e.R.Match(words)
	case 'w':
		for _, w := range e.Words {
			if !words[w] {
				return false
			}
		}
	}
	return true
}

// MatchText is Match the way eMule's Kad nodes do it: a word counts when
// the name holds it anywhere, also inside a longer word.
func (e *Expr) MatchText(lowerName string) bool {
	switch e.Op {
	case 'a':
		return e.L.MatchText(lowerName) && e.R.MatchText(lowerName)
	case 'o':
		return e.L.MatchText(lowerName) || e.R.MatchText(lowerName)
	case 'n':
		return e.L.MatchText(lowerName) && !e.R.MatchText(lowerName)
	case 'w':
		for _, w := range e.Words {
			if !strings.Contains(lowerName, w) {
				return false
			}
		}
	}
	return true
}

// WordSet is the set of a name's words, for Match.
func WordSet(name string) map[string]bool {
	set := map[string]bool{}
	for _, w := range NameWords(name) {
		set[w] = true
	}
	return set
}

// WordTerm writes one word of a search expression.
func WordTerm(word string) []byte {
	var w Writer
	w.U8(0x01)
	w.Str(word)
	return w.Bytes()
}

// AnyOf writes "one of these words" as a balanced tree of ORs, so that many
// words stay within the depth that servers and nodes accept.
func AnyOf(words []string) []byte {
	if len(words) == 1 {
		return WordTerm(words[0])
	}
	half := len(words) / 2
	return append(append([]byte{0x00, 0x01}, AnyOf(words[:half])...), AnyOf(words[half:])...)
}

// AllOf joins terms with AND.
func AllOf(terms [][]byte) []byte {
	var w Writer
	for i, term := range terms {
		if i < len(terms)-1 {
			w.U16(0) // AND
		}
		w.Write(term)
	}
	return w.Bytes()
}
