package redact

import (
	"regexp"
	"strings"
	"unicode"
)

// maxCallLength bounds a call and the search for its closing parenthesis, so
// that a long run of calls does not take quadratic time.
const maxCallLength = 4096

var (
	// callExprRe matches a function call in code: a lowercase, optionally
	// dotted name (base64, os.environ.get) whose words hold at most one short
	// run of digits, arguments without digits or unusual punctuation, and
	// further attributes and method calls. The closing parenthesis is optional
	// because an unquoted value ends at the first quote, comma or space.
	// Values such as xk9(fT3)qz8 are still reported; one that has only letters
	// after an open parenthesis cannot be told from a call and is not.
	callExprRe = regexp.MustCompile(`^_*[a-z]+[0-9]{0,3}[a-z]*(?:[_.]+[a-z]+[0-9]{0,3}[a-z]*)*_*` +
		callArgs + `(?:\.[a-z_]+(?:` + callArgs + `)?)*\[?\\?$`)
	// nextCallRe matches what stands between a call and the parenthesis of the
	// next one in the same expression: get("X").strip(, get("X")["a"].get(,
	// get("X") or name or get(.
	nextCallRe = regexp.MustCompile(`^` + access + operand + `*\(`)
	// fallbackRe matches what stands between a call and the quote of its
	// fallback value: get("X") or "...", get("X")["a"] || name || "...".
	fallbackRe = regexp.MustCompile(`^` + access + operand + `*[)\s]*` + orOperator + `\s*\\?["']`)
	// callEndRe matches the end of a complete call and what is read from it.
	callEndRe = regexp.MustCompile(`\)(?:\.[a-z_]+|\[["'A-Za-z_]*\]?)*$`)
)

const (
	callArgs   = `\([A-Za-z_.:,"'(\[\]=*-]*\)*`
	orOperator = `(?:\bor\b|\|\||\?\?)`
	access     = `(?:\s*\.[A-Za-z_]\w*|\[[^\]\n]*\])*`
	operand    = `(?:[)\s]*` + orOperator + `\s*[A-Za-z_]\w*` + access + `)`
)

// callHead returns the start of the value at text[start], up to where
// keyValueRe ends an unquoted value and without the brackets of an inline
// collection around it.
func callHead(text string, start int) string {
	head := text[start:min(len(text), start+maxCallLength)]
	if i := strings.IndexAny(head, " \t\r\n\"',;"); i >= 0 {
		head = head[:i]
	}
	return strings.TrimRight(head, "]}")
}

// isCall reports whether v is a function call without a secret in its
// arguments, or the start of one that an unquoted value was cut from.
func isCall(v string) bool {
	if len(v) > maxCallLength {
		return false
	}
	return callExprRe.MatchString(v) ||
		callEndRe.MatchString(v) && callExprRe.MatchString(callHead(v, 0)) && len(callSecrets(v, 0)) == 0
}

// callSecrets returns the offsets of the arguments that look like a secret in
// the call that starts at text[start], and nothing when no call starts there.
// They are not part of an unquoted value, so os.environ.get("X", "<secret>")
// needs its own check.
func callSecrets(text string, start int) [][2]int {
	head := callHead(text, start)
	if !callExprRe.MatchString(head) {
		return nil
	}
	var out [][2]int
	for _, arg := range callArguments(text, start+strings.IndexByte(head, '(')) {
		if v := text[arg[0]:arg[1]]; secretValue(v) && randomShape(v) {
			out = append(out, arg)
		}
	}
	return out
}

// callArguments returns the offsets of the string literals and bare words in
// the call whose opening parenthesis is at text[open], in the calls chained to
// it, and of a fallback value after them. A call may span lines; one that is
// never closed ends with its first line.
func callArguments(text string, open int) [][2]int {
	var out [][2]int
	depth, firstLine := 0, -1
	end := min(len(text), open+maxCallLength)
	for i := open; i < end; i++ {
		switch text[i] {
		case '\n':
			if firstLine < 0 {
				firstLine = len(out)
			}
		case '(':
			depth++
		case ')':
			if depth--; depth > 0 {
				continue
			}
			rest := text[i+1 : end]
			if m := nextCallRe.FindStringIndex(rest); m != nil {
				// Continue at the parenthesis that the match ends with.
				i += m[1] - 1
				continue
			}
			if m := fallbackRe.FindStringIndex(rest); m != nil {
				quote := i + m[1]
				if e, _ := literalEnd(text, quote); e >= 0 {
					out = append(out, [2]int{quote + 1, e})
				}
			}
			return out
		case '"', '\'':
			if e, next := literalEnd(text, i); e >= 0 {
				out = append(out, [2]int{i + 1, e})
				i = next
			}
		case ' ', '\t', '\r', ',', ';', '\\':
		default:
			n := strings.IndexAny(text[i:end], " \t\r\n\"',;()\\")
			if n < 0 {
				n = end - i
			}
			out = append(out, [2]int{i, i + n})
			i += n - 1
		}
	}
	if firstLine >= 0 {
		return out[:firstLine]
	}
	return out
}

// literalEnd returns the end of the string literal that opens with the quote
// at text[open] and the offset of its closing quote, or -1 when the line ends
// first. In code embedded in a JSON string both quotes are escaped.
func literalEnd(text string, open int) (end, next int) {
	escaped := open > 0 && text[open-1] == '\\'
	for i := open + 1; i < len(text); i++ {
		switch text[i] {
		case '\n':
			return -1, -1
		case '\\':
			if escaped && i+1 < len(text) && text[i+1] == text[open] {
				return i, i + 1
			}
			i++
		case text[open]:
			return i, i
		}
	}
	return -1, -1
}

// randomShape reports a value with a word in which letters and digits
// alternate at least three times, as in generated tokens. Names, file names
// and dotted keys (prod-db-01, config/oauth2.json, auth.v2.label) keep their
// digits together.
func randomShape(v string) bool {
	changes := 0
	var prev rune
	for _, r := range v {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			changes, prev = 0, 0
			continue
		case prev != 0 && unicode.IsDigit(prev) != unicode.IsDigit(r):
			if changes++; changes >= 3 {
				return true
			}
		}
		prev = r
	}
	return false
}
