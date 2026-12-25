package engine

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tinwritescode/ugrammar/internal/text"
)

// Result is a finished check. Notes is empty unless reasons were asked for and something changed.
type Result struct {
	Original  string
	Corrected string
	Notes     []string
}

// tag matches a tag name in any ASCII case; (?i) would also fold letters like "ſ".
func tag(name string) string {
	var b strings.Builder
	for _, c := range name {
		b.WriteString("[" + string(c) + string(unicode.ToUpper(c)) + "]")
	}
	return b.String()
}

const maxNotes = 6

var (
	reactionBlock = regexp.MustCompile(`(?s)<` + tag("reaction") + `>(.*?)(?:</` + tag("reaction") + `>|$)`)
	notesBlock    = regexp.MustCompile(`(?s)<` + tag("notes") + `>(.*?)(?:</` + tag("notes") + `>|$)`)
	noteSplit     = regexp.MustCompile(`<[bB][rR]` + text.JSSpaceClass + `*/?>|\n`)
	noteBullet    = regexp.MustCompile(`^` + text.JSSpaceClass + `*(?:[-*•]+|[0-9]+[.)]` + text.JSSpaceClass + `)` + text.JSSpaceClass + `*`)
	correctedOpen = regexp.MustCompile(`<` + tag("corrected") + `>`)
	corrected     = regexp.MustCompile(`(?s)<` + tag("corrected") + `>(.*?)</` + tag("corrected") + `>`)
	fence         = regexp.MustCompile("(?s)^```[a-zA-Z]*\n(.*?)\n?```$")
	quoted        = regexp.MustCompile(`(?s)^(?:".*"|“.*”|'.*')$`)
	curly         = strings.NewReplacer("‘", "'", "’", "'", "“", `"`, "”", `"`)
)

// parseReaction is the text inside <reaction>, or the whole reply when the model skipped the tags.
func parseReaction(raw string) (string, error) {
	if m := reactionBlock.FindStringSubmatch(raw); m != nil {
		raw = m[1]
	}
	if r := text.Trim(raw); r != "" {
		return r, nil
	}
	return "", &Error{Kind: BadResponse, Message: "Empty response"}
}

func parseNotes(raw string) []string {
	m := notesBlock.FindStringSubmatch(raw)
	if m == nil {
		return nil
	}
	var out []string
	for _, l := range noteSplit.Split(m[1], -1) {
		if l = text.Trim(noteBullet.ReplaceAllString(l, "")); l != "" && len(out) < maxNotes {
			out = append(out, l)
		}
	}
	return out
}

// cleanOutput is the corrected text in a model reply; false when <corrected> was opened but never closed
// (the reply was cut off).
func cleanOutput(raw, original string) (string, bool) {
	s := text.Trim(raw)
	if m := corrected.FindStringSubmatch(s); m != nil {
		return strings.TrimSuffix(strings.TrimPrefix(m[1], "\n"), "\n"), true
	}
	if correctedOpen.MatchString(s) {
		return "", false
	}
	if m := fence.FindStringSubmatch(s); m != nil {
		s = text.Trim(m[1])
	}
	if quoted.MatchString(s) && !quoted.MatchString(text.Trim(original)) {
		_, first := utf8.DecodeRuneInString(s)
		_, last := utf8.DecodeLastRuneInString(s)
		s = text.Trim(s[first : len(s)-last])
	}
	return s, true
}

func isWordChar(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// restoreWord puts w's own casing back wherever it stands as a whole word. A match that fails the boundary
// check is retried one character later, so overlapping candidates are not missed.
func restoreWord(s, w string) string {
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(w))
	var b strings.Builder
	last, at := 0, 0
	for {
		m := re.FindStringIndex(s[at:])
		if m == nil {
			break
		}
		start, end := at+m[0], at+m[1]
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if isWordChar(before) || isWordChar(after) {
			_, size := utf8.DecodeRuneInString(s[start:])
			at = start + size
			continue
		}
		b.WriteString(s[last:start] + w)
		last, at = end, end
	}
	return b.String() + s[last:]
}

// postProcess undoes what models like to change: the case of dictionary words, and straight quotes.
func postProcess(original, corrected string, dictionary []string) string {
	for _, w := range dictionary {
		if w != "" {
			corrected = restoreWord(corrected, w)
		}
	}
	if !strings.ContainsAny(original, "‘’“”") {
		corrected = curly.Replace(corrected)
	}
	return corrected
}

// finish turns a raw model reply to r into the result the app shows.
func finish(r Request, raw string) (Result, error) {
	bad := func(msg string) (Result, error) { return Result{}, &Error{Kind: BadResponse, Message: msg} }
	out, whole := cleanOutput(raw, r.Text)
	if !whole {
		return bad("Response was cut off")
	}
	out = postProcess(r.Text, out, r.Dictionary)
	if out == "" {
		return bad("Empty response")
	}
	if text.Len16(out) > text.Len16(r.Text)*4+40 {
		return bad("Response far longer than input")
	}
	res := Result{Original: r.Text, Corrected: out}
	if r.Explain && out != r.Text {
		res.Notes = parseNotes(raw)
	}
	return res, nil
}
