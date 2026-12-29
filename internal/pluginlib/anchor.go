package pluginlib

import (
	"fmt"
	"strings"
)

// Review items produced by the LLM often quote the contract loosely (paraphrased, elided or
// replacd punctuation). The viewer highlights items by matching source_text against the
// parsed document, so loose quotes silently fail to locate. anchorReviewItems rewrites each
// item's source_text to an exact substring of the document (exact or best-effort fuzzy) and
// records rune offsets + quality so the UI can always jump to the original text.

type anchorHit struct {
	Text    string
	Start   int    // rune offset in original document
	End     int    // exclusive
	Quality string // "exact" | "fuzzy" | "clause"
}

func normalizeWithIndex(s string) ([]rune, []int) {
	rs := []rune(s)
	out := make([]rune, 0, len(rs))
	idx := make([]int, 0, len(rs))
	for i, r := range rs {
		if ignorableRune(r) {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r = r + ('a' - 'A')
		}
		out = append(out, r)
		idx = append(idx, i)
	}
	return out, idx
}

func ignorableRune(r rune) bool {
	if r <= 0x20 || r == 0x3000 || r == 0x00A0 || r == 0xFEFF {
		return true
	}
	switch r {
	case '，', '。', '；', '：', '、', '！', '？', '“', '”', '‘', '’', '（', '）', '【', '】', '《', '》', '〈', '〉', '「', '」', '『', '』', '—', '…', '·', '～',
		',', '.', ';', ':', '!', '?', '"', '\'', '(', ')', '[', ']', '{', '}', '<', '>', '-', '_', '/', '\\', '|', '`', '~', '*', '#', '@', '%', '^', '&', '+', '=':
		return true
	}
	return false
}

type samState struct {
	next     map[rune]int
	link     int
	maxLen   int
	firstPos int
}

type suffixAutomaton struct {
	states []samState
	last   int
}

func newSAM(doc []rune) *suffixAutomaton {
	s := &suffixAutomaton{states: []samState{{next: map[rune]int{}, link: -1}}}
	for i, c := range doc {
		cur := len(s.states)
		s.states = append(s.states, samState{next: map[rune]int{}, maxLen: s.states[s.last].maxLen + 1, firstPos: i})
		p := s.last
		for p >= 0 {
			if _, ok := s.states[p].next[c]; ok {
				break
			}
			s.states[p].next[c] = cur
			p = s.states[p].link
		}
		if p < 0 {
			s.states[cur].link = 0
		} else {
			q := s.states[p].next[c]
			if s.states[p].maxLen+1 == s.states[q].maxLen {
				s.states[cur].link = q
			} else {
				clone := len(s.states)
				cp := samState{next: map[rune]int{}, link: s.states[q].link, maxLen: s.states[p].maxLen + 1, firstPos: s.states[q].firstPos}
				for k, v := range s.states[q].next {
					cp.next[k] = v
				}
				s.states = append(s.states, cp)
				for p >= 0 {
					if to, ok := s.states[p].next[c]; ok && to == q {
						s.states[p].next[c] = clone
						p = s.states[p].link
					} else {
						break
					}
				}
				s.states[q].link = clone
				s.states[cur].link = clone
			}
		}
		s.last = cur
	}
	return s
}

// longestCommon returns the length of the longest substring of query that occurs in the doc
// and the inclusive end rune index of an occurrence in doc.
func (s *suffixAutomaton) longestCommon(query []rune) (best, end int) {
	v, l := 0, 0
	for _, c := range query {
		for v != 0 {
			if _, ok := s.states[v].next[c]; ok {
				break
			}
			v = s.states[v].link
			l = s.states[v].maxLen
		}
		if to, ok := s.states[v].next[c]; ok {
			v = to
			l++
		} else {
			v, l = 0, 0
		}
		if l > best {
			best = l
			end = s.states[v].firstPos
		}
	}
	return best, end
}

// anchorReviewItems rewrites source_text of each item to an exact document substring.
func anchorItems(items []map[string]any, text string) {
	if len(items) == 0 || strings.TrimSpace(text) == "" {
		return
	}
	doc := []rune(text)
	normDoc, docIdx := normalizeWithIndex(text)
	if len(normDoc) < 4 {
		return
	}
	var sam *suffixAutomaton
	for _, it := range items {
		if it == nil {
			continue
		}
		src := strings.TrimSpace(strOf(it["source_text"]))
		if placeholderQuote(src) {
			// Model answers like "无" mean "no clause to quote" — clear instead of anchoring noise,
			// but still allow a clause-number fallback below.
			src = ""
			it["source_text"] = ""
		}
		hit := anchorQuote(doc, normDoc, docIdx, src, func() *suffixAutomaton {
			if sam == nil {
				sam = newSAM(normDoc)
			}
			return sam
		})
		if hit == nil {
			if clause := strings.TrimSpace(strOf(it["clause_no"])); clause != "" {
				if h := anchorExact(doc, normDoc, docIdx, clause); h != nil && h.Start < h.End {
					// Expand a bare clause number to its sentence so the viewer shows clause context.
					cs, ce := expandToSentence(doc, h.Start, h.End, 120)
					h.Text = strings.TrimSpace(string(doc[cs:ce]))
					h.Start, h.End = cs, ce
					h.Quality = "clause"
					hit = h
				}
			}
		}
		if hit == nil {
			it["anchor_quality"] = "none"
			continue
		}
		it["source_text"] = hit.Text
		it["char_start"] = hit.Start
		it["char_end"] = hit.End
		it["anchor_quality"] = hit.Quality
	}
}

func anchorQuote(doc, normDoc []rune, docIdx []int, quote string, sam func() *suffixAutomaton) *anchorHit {
	if strings.TrimSpace(quote) == "" {
		return nil
	}
	if h := anchorExact(doc, normDoc, docIdx, quote); h != nil {
		return h
	}
	if docIdx == nil || len(doc) == 0 {
		return nil
	}
	normQ, _ := normalizeWithIndex(quote)
	if len(normQ) < 4 {
		return nil
	}
	best, end := sam().longestCommon(normQ)
	// Require a meaningful shared fragment: at least 8 runes and at least 40% of the quote.
	minLen := 8
	if len(normQ) < minLen {
		minLen = len(normQ)
	}
	if best < minLen || best*5 < len(normQ)*2 {
		return nil
	}
	startIdx := end - best + 1
	if startIdx < 0 || end >= len(docIdx) {
		return nil
	}
	s, e := docIdx[startIdx], docIdx[end]+1
	s, e = expandToSentence(doc, s, e, 120)
	return &anchorHit{Text: strings.TrimSpace(string(doc[s:e])), Start: s, End: e, Quality: "fuzzy"}
}

func anchorExact(doc, normDoc []rune, docIdx []int, quote string) *anchorHit {
	normQ, _ := normalizeWithIndex(quote)
	if len(normQ) < 2 || len(normQ) > len(normDoc) {
		return nil
	}
	pos := indexOfRunes(normDoc, normQ)
	if pos < 0 {
		return nil
	}
	s := docIdx[pos]
	e := docIdx[pos+len(normQ)-1] + 1
	return &anchorHit{Text: string(doc[s:e]), Start: s, End: e, Quality: "exact"}
}

func indexOfRunes(hay, needle []rune) int {
	n := len(needle)
	if n == 0 || n > len(hay) {
		return -1
	}
	first := needle[0]
	for i := 0; i+n <= len(hay); i++ {
		if hay[i] != first {
			continue
		}
		ok := true
		for j := 1; j < n; j++ {
			if hay[i+j] != needle[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// expandToSentence grows [s,e) to sentence boundaries, capped at maxSide runes per side.
func expandToSentence(doc []rune, s, e, maxSide int) (int, int) {
	if s < 0 {
		s = 0
	}
	if e > len(doc) {
		e = len(doc)
	}
	delim := func(r rune) bool {
		switch r {
		case '。', '；', '\n', '！', '？', ';', '\r':
			return true
		}
		return false
	}
	ns := s
	for ns > 0 && s-ns < maxSide && !delim(doc[ns-1]) {
		ns--
	}
	for ns < s && (doc[ns] == ' ' || doc[ns] == '\t' || doc[ns] == '\u3000') {
		ns++
	}
	ne := e
	for ne < len(doc) && ne-e < maxSide && !delim(doc[ne]) {
		ne++
	}
	if ne < len(doc) && delim(doc[ne]) && doc[ne] != '\n' && doc[ne] != '\r' && ne-e < maxSide {
		ne++
	}
	for ne > e && (doc[ne-1] == ' ' || doc[ne-1] == '\t' || doc[ne-1] == '\r') {
		ne--
	}
	return ns, ne
}

// placeholderQuote reports whether a quoted source text carries no locatable original clause.
func placeholderQuote(s string) bool {
	n, _ := normalizeWithIndex(s)
	if len(n) < 2 {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "无", "暂无", "无相关内容", "不适用", "n/a", "na", "none", "-", "—", "/":
		return true
	}
	return false
}

// anchorQualitySummary reports counts per quality for brief/logging.
func anchorQualitySummary(items []map[string]any) string {
	c := map[string]int{}
	for _, it := range items {
		q := fmt.Sprint(it["anchor_quality"])
		c[q]++
	}
	return fmt.Sprintf("exact=%d fuzzy=%d clause=%d none=%d", c["exact"], c["fuzzy"], c["clause"], c["none"])
}

// strOf extracts a trimmed string from a loosely typed map value.
func strOf(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// AnchorItems rewrites every item's source_text to an exact (or expanded fuzzy/clause)
// substring of the source document and records char_start / char_end / anchor_quality.
func AnchorItems(items []map[string]any, text string) {
	anchorItems(items, text)
}
