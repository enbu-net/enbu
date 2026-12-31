package main

import (
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

// rejection names a selected item that cannot be shared, and why.
type rejection struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Names typed or picked on this device enter the shared space in one spelling.
func (o *operation) normalize() {
	for _, p := range []*string{&o.Name, &o.CopyAs, &o.Label} {
		*p = next.NormalizeName(*p)
	}
	for i := range o.Batch {
		o.Batch[i].Label = next.NormalizeName(o.Batch[i].Label)
	}
}

func nameReason(p next.NameProblem) string {
	switch p {
	case next.NameEmpty:
		return "名前か、フォルダー名の一部が空です。"
	case next.NameTooLong:
		return "名前が長すぎます。フォルダー名を含めて UTF-8 で512バイト以内にしてください。"
	case next.NameEncoding:
		return "名前を文字として読み取れません。"
	case next.NameReserved:
		return "「.」と「..」は名前に使えません。"
	case next.NameSpace:
		return "名前の先頭か末尾に空白があります。"
	case next.NameSeparator:
		return "名前に「:」や「\\」は使えません。"
	case next.NameHidden:
		return "見えない文字か、表示の向きを変える文字が含まれています。"
	default:
		return "名前の文字の形式をそろえられませんでした。"
	}
}

func nameMessage(e *next.NameError) string {
	return fmt.Sprintf("「%s」は使えません。%s", visibleName(e.Name), nameReason(e.Problem))
}

// visibleName spells out characters that a dialog would hide or that would
// reorder the text around them.
func visibleName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(name, "\ufffd") {
		if next.HiddenRune(r) {
			_, _ = fmt.Fprintf(&b, "[U+%04X]", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (g *fileGroup) reject(name, reason string) {
	g.rejected = append(g.rejected, rejection{Name: visibleName(name), Reason: reason})
}

// Two local files can become one shared name. Neither is chosen silently.
func (g *fileGroup) rejectDuplicates() {
	count := map[string]int{}
	for _, item := range g.items {
		count[item.name]++
	}
	kept := g.items[:0]
	for _, item := range g.items {
		if count[item.name] == 1 {
			kept = append(kept, item)
			continue
		}
		g.reject(item.name, "共有すると同じ名前になる項目が、ほかにも選ばれています。")
	}
	g.items = kept
}

// reject reports a bounded sample and the exact total.
func (r *response) reject(g *fileGroup) {
	r.Rejected, r.Blocked = g.rejected[:min(len(g.rejected), pageRows)], len(g.rejected)
}
