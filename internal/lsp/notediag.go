package lsp

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Diagnostic codes about the note as a whole and about link spelling.
const (
	codeUnfiled        = "unfiled"
	codeDuplicateTitle = "duplicate-title"
	codeSimilarTitle   = "similar-title"
	codeLinkSpelling   = "link-spelling"
	codeOrphan         = "orphan"
)

// similarTitleMinRunes keeps short titles out of the near-duplicate check,
// where one edit is most of the title.
const similarTitleMinRunes = 5

// maxSimilarTitles bounds the notes one similar-title diagnostic names.
const maxSimilarTitles = 3

// retargetData travels with a diagnostic whose fix rewrites one link: Raw is
// the link as written, Target the target it should name.
type retargetData struct {
	Raw    string `json:"raw"`
	Target string `json:"target"`
}

// noteDiagnostics reports what concerns the note itself: unfiled, a title
// another note shares, a title one edit from another, and links that only
// resolve because resolution ignores case and Unicode form.
func (c *docContext) noteDiagnostics() []Diagnostic {
	out := c.spellingDiagnostics()
	n := c.snap.note(c.path)
	if n == nil {
		return out
	}
	if d, ok := c.connectionDiagnostic(n); ok {
		out = append(out, d)
	}
	return append(out, c.titleDiagnostics()...)
}

// connectionDiagnostic reports an unfiled note while the vault has a Home,
// and otherwise an orphan: a note no other note links to, as `bn find
// --orphan` reads the graph.
func (c *docContext) connectionDiagnostic(n *vault.Note) (Diagnostic, bool) {
	ix := c.snap.filingIndex()
	switch {
	case ix.Active() && ix.Unfiled(n):
		return Diagnostic{
			Range: c.li.lineRange(0), Severity: severityInfo, Code: codeUnfiled, Source: diagnosticSource,
			Message: "Unfiled: no hub link connects this note to Home",
		}, true
	case !ix.Active() && query.Orphan(c.snap.graph)(n):
		return Diagnostic{
			Range: c.li.lineRange(0), Severity: severityInfo, Code: codeOrphan, Source: diagnosticSource,
			Message: "Orphan: no other note links here",
		}, true
	}
	return Diagnostic{}, false
}

func (c *docContext) titleDiagnostics() []Diagnostic {
	title := noteTitle(c.path)
	if others := c.snap.sameTitle(c.path, title); len(others) > 0 {
		return []Diagnostic{{
			Range: c.li.lineRange(0), Severity: severityWarning, Code: codeDuplicateTitle, Source: diagnosticSource,
			Message: fmt.Sprintf("Other notes are also titled %q, so a bare [[%s]] is ambiguous: %s", title, title, strings.Join(others, ", ")),
		}}
	}
	if similar := c.snap.similarTitles(c.path, title); len(similar) > 0 {
		return []Diagnostic{{
			Range: c.li.lineRange(0), Severity: severityInfo, Code: codeSimilarTitle, Source: diagnosticSource,
			Message: "A title one edit away exists: " + strings.Join(similar, ", "),
		}}
	}
	return nil
}

// sameTitle lists the other notes a bare link to title would also name.
func (s *snapshot) sameTitle(path, title string) []string {
	var out []string
	for _, key := range s.graph.ResolveTarget(title) {
		if p := s.graph.PathsByTitle[key]; p != "" && p != path {
			out = append(out, s.relPath(p))
		}
	}
	sort.Strings(out)
	return out
}

// similarTitles lists notes whose title is one edit from title, ignoring
// differences only in digits, so dated and numbered series stay quiet.
func (s *snapshot) similarTitles(path, title string) []string {
	folded := foldTitle(title)
	if utf8.RuneCountInString(folded) < similarTitleMinRunes {
		return nil
	}
	var out []string
	for _, n := range s.notes {
		other := foldTitle(n.Title())
		if n.Path == path || other == folded || stripDigits(other) == stripDigits(folded) {
			continue
		}
		if textnorm.EditDistance(folded, other) == 1 {
			out = append(out, s.relPath(n.Path))
		}
	}
	sort.Strings(out)
	return out[:min(len(out), maxSimilarTitles)]
}

func stripDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return -1
		}
		return r
	}, s)
}

// spellingDiagnostics reports links that resolve only because resolution
// ignores case and Unicode form; the fix spells the title exactly.
func (c *docContext) spellingDiagnostics() []Diagnostic {
	var out []Diagnostic
	for _, dl := range c.links() {
		paths := c.snap.resolve(dl.link)
		if len(paths) != 1 || dl.link.Title() == "" {
			continue
		}
		exact := noteTitle(paths[0])
		if exact == dl.link.Title() {
			continue
		}
		out = append(out, Diagnostic{
			Range: c.li.rangeOf(dl.start, dl.end), Severity: severityInfo, Code: codeLinkSpelling, Source: diagnosticSource,
			Message: fmt.Sprintf("%q resolves to %q only by ignoring case or Unicode form", dl.link.Title(), exact),
			Data:    mustJSON(retargetData{Raw: dl.link.Raw, Target: withTitle(dl.link.Target, exact)}),
		})
	}
	return out
}

// withTitle replaces the last path segment of a link target.
func withTitle(target, title string) string {
	if i := strings.LastIndexByte(target, '/'); i >= 0 {
		return target[:i+1] + title
	}
	return title
}

// closestTitles suggests existing titles for a broken target: those within
// a quarter of the target's length in edits (at least two), nearest first.
func (s *snapshot) closestTitles(target string, limit int) []string {
	want := foldTitle(target)
	maxDist := max(2, utf8.RuneCountInString(want)/4)
	type cand struct {
		title string
		dist  int
	}
	var cands []cand
	for key := range s.graph.Titles {
		title := s.title(key)
		if d := textnorm.EditDistance(want, foldTitle(title)); d <= maxDist {
			cands = append(cands, cand{title, d})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].title < cands[j].title
	})
	var out []string
	for _, c := range cands {
		if len(out) == limit {
			break
		}
		if !containsString(out, c.title) {
			out = append(out, c.title)
		}
	}
	return out
}
