package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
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

// linkDeskIDs makes each desk id of a Markdown text a link, "[T1903a](desk:T1903a)":
// a thread id is T and 1 to 6 digits, an ask id adds 1 lower-case letter.
// Only the rendered text changes; callers keep the original for everything else.
//
// An id needs a word boundary on both sides (a byte of 0x80 or more is not a
// word byte). It is not linked after one of / \ . - : # @ = & ? % + ~ $ !,
// before "/", or before "." or "-" and a letter or digit, so paths, branches
// and files stay as they are. Linking twice gives the same text as linking
// once.
//
// NSGo's parser (the one the TextView reads) decides what is prose. Its
// document keeps no offsets into the text, so the links are tried: the
// result is parsed and must have the shape of the original with only the
// new links added, each a link that holds its id. So code, HTML, math,
// references, definitions and every link and image, whatever they hold,
// stay as they are, in quotes, lists and tables too. A link can change how
// its neighbours parse (a star beside it may start emphasis): the ids that
// keep the shape one by one are kept, and when together they break it, the
// ids beside a "*" or "~" stay plain; if that is not enough, the text is
// returned as it is.
func linkDeskIDs(text string) string {
	if !hasDeskCandidate(text) {
		return text
	}
	spans := deskIDSpans(nil, text, 0, len(text))
	if len(spans) == 0 {
		return text
	}
	orig := textview.Parse(text)
	shape, links := docShape(orig), deskLinks(orig)
	try := func(spans [][2]int) (string, bool) {
		out := insertDeskLinks(text, spans)
		d := textview.Parse(out)
		return out, deskLinks(d) == links+len(spans) && docShape(d) == shape
	}
	if out, ok := try(spans); ok {
		return out
	}
	var kept [][2]int
	for _, sp := range spans {
		if _, ok := try([][2]int{sp}); ok {
			kept = append(kept, sp)
		}
	}
	if len(kept) == 0 {
		return text
	}
	if out, ok := try(kept); ok {
		return out
	}
	var safe [][2]int
	for _, sp := range kept {
		beside := sp[0] > 0 && strings.IndexByte("*~", text[sp[0]-1]) >= 0 ||
			sp[1] < len(text) && strings.IndexByte("*~", text[sp[1]]) >= 0
		if !beside {
			safe = append(safe, sp)
		}
	}
	if len(safe) == 0 || len(safe) == len(kept) {
		return text
	}
	if out, ok := try(safe); ok {
		return out
	}
	return text
}

// keepsShape reports whether out parses as the document orig does.
func keepsShape(orig textview.Document, out string) bool {
	return sameShape(orig, textview.Parse(out))
}

// sameShape reports whether 2 documents have the same blocks and the same
// inlines, not counting the desk links of one that the other has as plain
// text.
func sameShape(a, b textview.Document) bool { return docShape(a) == docShape(b) }

// docShape is a signature of a document: its blocks, then its footnotes.
func docShape(d textview.Document) string {
	var b strings.Builder
	blocksShape(&b, d.Blocks)
	for _, f := range d.Footnotes {
		b.WriteString("note" + strconv.Quote(f.Label) + "(")
		blocksShape(&b, f.Children)
		b.WriteString(")")
	}
	return b.String()
}

// blocksShape writes a signature of blocks: a token for each, its fields
// and what it holds. A heading's anchor, made from its text, is left out.
func blocksShape(b *strings.Builder, blocks []textview.Block) {
	for _, bl := range blocks {
		switch x := bl.(type) {
		case textview.Paragraph:
			b.WriteString("p(" + inlineShape(x.Content) + ")")
		case textview.Heading:
			fmt.Fprintf(b, "h%d(%s)", x.Level, inlineShape(x.Content))
		case textview.Blockquote:
			fmt.Fprintf(b, "quote%d(", x.Alert)
			blocksShape(b, x.Children)
			b.WriteString(")")
		case textview.List:
			fmt.Fprintf(b, "list%v,%d,%v(", x.Ordered, x.Start, x.Loose)
			for _, it := range x.Items {
				fmt.Fprintf(b, "item%v,%v(", it.Task, it.Done)
				blocksShape(b, it.Children)
				b.WriteString(")")
			}
			b.WriteString(")")
		case textview.CodeBlock:
			b.WriteString("code" + strconv.Quote(x.Language) + strconv.Quote(x.Meta) + strconv.Quote(x.Code) + ";")
		case textview.Table:
			fmt.Fprintf(b, "table%v(", x.Align)
			for _, row := range append([][]textview.TableCell{x.Head}, x.Rows...) {
				b.WriteString("row(")
				for _, c := range row {
					fmt.Fprintf(b, "cell%d(%s)", c.ColSpan, inlineShape(c.Content))
				}
				b.WriteString(")")
			}
			b.WriteString(")")
		case textview.Details:
			fmt.Fprintf(b, "details%v(%s:", x.Open, inlineShape(x.Summary))
			blocksShape(b, x.Children)
			b.WriteString(")")
		case textview.Math:
			b.WriteString("math" + strconv.Quote(x.TeX) + ";")
		case textview.Custom:
			b.WriteString(customShape(x) + "(")
			blocksShape(b, x.Children)
			b.WriteString(inlineShape(x.Content) + ")")
		default:
			fmt.Fprintf(b, "%T;", bl)
		}
	}
}

// customShape is a signature of a custom node's name, text and attributes.
func customShape(c textview.Custom) string {
	return "custom" + strconv.Quote(c.Name) + strconv.Quote(c.Text) + fmt.Sprint(c.Attributes)
}

// inlineShape is a signature of inlines: a token for each, the text of the
// leaves, adjacent text merged, and a desk link that holds only its id as
// that text, unless it is inside another link.
func inlineShape(ins []textview.Inline) string { return inlineShapeIn(ins, false) }

// inlineShapeIn is inlineShape inside a link or not: NSGo's parser keeps a
// link inside a link's text, where a desk link changes what a press opens.
func inlineShapeIn(ins []textview.Inline, inLink bool) string {
	var sig, text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			sig.WriteString("t" + strconv.Quote(text.String()) + ";")
			text.Reset()
		}
	}
	wrap := func(kind string, content []textview.Inline) {
		flush()
		sig.WriteString(kind + "(" + inlineShapeIn(content, inLink) + ")")
	}
	leaf := func(token string) {
		flush()
		sig.WriteString(token + ";")
	}
	for _, in := range ins {
		switch x := in.(type) {
		case textview.Text:
			text.WriteString(x.Text)
		case textview.Link:
			if id, ok := deskLinkID(x); ok && !inLink {
				text.WriteString(id)
				continue
			}
			flush()
			sig.WriteString("link" + strconv.Quote(x.URL) + strconv.Quote(x.Title) + "(" + inlineShapeIn(x.Content, true) + ")")
		case textview.Strong:
			wrap("strong", x.Content)
		case textview.Emphasis:
			wrap("em", x.Content)
		case textview.Strikethrough:
			wrap("strike", x.Content)
		case textview.Underline:
			wrap("u", x.Content)
		case textview.Mark:
			wrap(fmt.Sprintf("mark%v", x.Color), x.Content)
		case textview.Superscript:
			wrap("sup", x.Content)
		case textview.Subscript:
			wrap("sub", x.Content)
		case textview.Small:
			wrap("small", x.Content)
		case textview.Custom:
			wrap(customShape(x), x.Content)
		case textview.Code:
			leaf("code" + strconv.Quote(x.Code))
		case textview.Keyboard:
			leaf("kbd" + strconv.Quote(x.Text))
		case textview.Math:
			leaf("math" + strconv.Quote(x.TeX) + strconv.FormatBool(x.Display))
		case textview.Image:
			leaf("img" + strconv.Quote(x.Src) + strconv.Quote(x.Alt) + strconv.Quote(x.Title))
		case textview.Break:
			leaf("br")
		case textview.FootnoteReference:
			leaf("ref" + strconv.Quote(x.Label))
		default:
			leaf(fmt.Sprintf("%T", in))
		}
	}
	flush()
	return sig.String()
}

// deskLinkID returns the id of a desk link that holds only its id as text.
func deskLinkID(l textview.Link) (string, bool) {
	id, ok := strings.CutPrefix(l.URL, "desk:")
	if !ok || l.Title != "" || len(l.Content) == 0 {
		return "", false
	}
	var text strings.Builder
	for _, in := range l.Content {
		t, ok := in.(textview.Text)
		if !ok {
			return "", false
		}
		text.WriteString(t.Text)
	}
	return id, text.String() == id
}

// deskLinks counts a document's desk links that hold only their id, and
// are not inside another link.
func deskLinks(d textview.Document) int {
	n := 0
	var inlines func([]textview.Inline)
	inlines = func(ins []textview.Inline) {
		for _, in := range ins {
			if l, ok := in.(textview.Link); ok {
				if _, ok := deskLinkID(l); ok {
					n++
				}
				continue
			}
			inlines(inlineChildren(in))
		}
	}
	var blocks func([]textview.Block)
	blocks = func(bs []textview.Block) {
		for _, bl := range bs {
			switch x := bl.(type) {
			case textview.Paragraph:
				inlines(x.Content)
			case textview.Heading:
				inlines(x.Content)
			case textview.Blockquote:
				blocks(x.Children)
			case textview.List:
				for _, it := range x.Items {
					blocks(it.Children)
				}
			case textview.Table:
				for _, row := range append([][]textview.TableCell{x.Head}, x.Rows...) {
					for _, c := range row {
						inlines(c.Content)
					}
				}
			case textview.Details:
				inlines(x.Summary)
				blocks(x.Children)
			case textview.Custom:
				blocks(x.Children)
				inlines(x.Content)
			}
		}
	}
	blocks(d.Blocks)
	for _, f := range d.Footnotes {
		blocks(f.Children)
	}
	return n
}

// inlineChildren is the content an inline holds, nil for a leaf.
func inlineChildren(in textview.Inline) []textview.Inline {
	switch x := in.(type) {
	case textview.Link:
		return x.Content
	case textview.Strong:
		return x.Content
	case textview.Emphasis:
		return x.Content
	case textview.Strikethrough:
		return x.Content
	case textview.Underline:
		return x.Content
	case textview.Mark:
		return x.Content
	case textview.Superscript:
		return x.Content
	case textview.Subscript:
		return x.Content
	case textview.Small:
		return x.Content
	case textview.Custom:
		return x.Content
	}
	return nil
}
