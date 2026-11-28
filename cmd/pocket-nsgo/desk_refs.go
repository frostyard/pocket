package main

import (
	"regexp"
	"strings"
)

// deskIDRef is a whole desk id: a thread (T1903) or an ask (T1903a).
var deskIDRef = regexp.MustCompile(`^T[0-9]{1,6}[a-z]?$`)

// insertDeskLinks writes text with each span a link.
func insertDeskLinks(text string, spans [][2]int) string {
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		if sp[0] < last {
			continue
		}
		id := text[sp[0]:sp[1]]
		b.WriteString(text[last:sp[0]])
		b.WriteString("[" + id + "](desk:" + id + ")")
		last = sp[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// deskIDSpans adds the desk ids of text[from:to] to spans.
func deskIDSpans(spans [][2]int, text string, from, to int) [][2]int {
	for i := from; i < to; i++ {
		if text[i] != 'T' {
			continue
		}
		if end := deskIDEnd(text, i); end > i && end <= to {
			spans = append(spans, [2]int{i, end})
			i = end - 1
		}
	}
	return spans
}

// hasDeskCandidate reports whether text has a T and a digit after it: most
// rows have none, and the transcript builds its rows again on each revision.
func hasDeskCandidate(text string) bool {
	for i := strings.IndexByte(text, 'T'); i >= 0; {
		if i+1 < len(text) && text[i+1] >= '0' && text[i+1] <= '9' {
			return true
		}
		next := strings.IndexByte(text[i+1:], 'T')
		if next < 0 {
			return false
		}
		i += 1 + next
	}
	return false
}

// isWordByte is the ASCII \w: a byte of 0x80 or more is a boundary.
func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// deskIDEnd returns where the desk id at p[i] ends, or 0 when none starts there.
func deskIDEnd(p string, i int) int {
	if i > 0 && (isWordByte(p[i-1]) || strings.IndexByte(`/\.-:#@=&?%+~$!`, p[i-1]) >= 0) {
		return 0
	}
	j := i + 1
	for j < len(p) && p[j] >= '0' && p[j] <= '9' {
		j++
	}
	if n := j - i - 1; n < 1 || n > 6 {
		return 0
	}
	if j < len(p) && p[j] >= 'a' && p[j] <= 'z' {
		j++
	}
	if j < len(p) {
		c := p[j]
		switch {
		case isWordByte(c), c == '/':
			return 0
		case (c == '.' || c == '-') && j+1 < len(p) && isWordByte(p[j+1]) && p[j+1] != '_':
			return 0
		}
	}
	return j
}

// openDeskID follows a desk id: an open ask opens in the Inbox, any other
// ask or thread id opens its thread in In motion.
func (a *App) openDeskID(id string) {
	if !deskIDRef.MatchString(id) {
		a.toast("Not a desk id: " + id)
		return
	}
	threadID := id
	if last := id[len(id)-1]; last >= 'a' && last <= 'z' {
		threadID = id[:len(id)-1]
		for _, it := range a.inboxItems() {
			if it.key == "a:"+id {
				a.goPlace("x:inbox")
				a.inboxSel = "a:" + id
				return
			}
		}
	}
	a.openNumberThread(threadID)
}

// linkDeskIDs makes the Desk ids in text links (desk:T13), outside code
// and links. Not ported yet: the NSGo client keeps the text as it is.
func linkDeskIDs(text string) string { return text }
