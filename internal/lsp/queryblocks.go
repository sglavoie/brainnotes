package lsp

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// queryBlockBudget bounds the time one hover spends running a block, the same
// order as the browser's per-page budget.
const queryBlockBudget = 2 * time.Second

var fenceOpen = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \t]*([^`\\s]*)")

// queryFence is one `bn-query` fenced block in a note.
type queryFence struct {
	// start and end bound the whole fence, delimiters included.
	start, end int
	// contentStart and contentEnd bound the block's body.
	contentStart, contentEnd int
}

func (f queryFence) contains(offset int) bool { return offset >= f.start && offset <= f.end }

func (f queryFence) inContent(offset int) bool {
	return offset >= f.contentStart && offset <= f.contentEnd
}

// queryFences finds the `bn-query` blocks in a note body, using CommonMark's
// fence rules: a run of three or more backticks or tildes opens a block, and
// a run of the same character at least as long closes it. An unclosed block
// runs to the end of the note, as it does when rendered.
func queryFences(text string, bodyStart int) []queryFence {
	var out []queryFence
	var open *queryFence
	marker := ""
	forEachLine(text, bodyStart, len(text), func(lineStart int, line string) {
		lineEnd := min(lineStart+len(line)+1, len(text))
		if open != nil {
			if closesFence(line, marker) {
				open.contentEnd, open.end = lineStart, lineStart+len(line)
				out = append(out, *open)
				open, marker = nil, ""
			}
			return
		}
		m := fenceOpen.FindStringSubmatch(line)
		if m == nil {
			return
		}
		marker = m[1]
		if strings.EqualFold(m[2], queryblock.Info) {
			open = &queryFence{start: lineStart, contentStart: lineEnd}
			return
		}
		open = &queryFence{start: -1} // a fence of another language masks its body
	})
	if open != nil {
		open.contentEnd, open.end = len(text), len(text)
		out = append(out, *open)
	}
	return filterQueryFences(out)
}

func filterQueryFences(in []queryFence) []queryFence {
	out := in[:0]
	for _, f := range in {
		if f.start >= 0 {
			out = append(out, f)
		}
	}
	return out
}

func closesFence(line, marker string) bool {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 {
		return false
	}
	t = strings.TrimRight(t, " \t")
	return len(t) >= len(marker) && strings.Trim(t, marker[:1]) == "" && t[0] == marker[0]
}

// queryEnv is the environment a block compiles against in this snapshot.
func (s *snapshot) queryEnv() queryexpr.Env {
	return queryexpr.Env{Root: s.root, Frontmatter: &s.cfg.Frontmatter, Graph: s.graph}
}

// checkQueryBlock compiles a block without running it, returning the message
// the browser would show in place of its result, or "".
func (s *snapshot) checkQueryBlock(spec queryblock.Spec) string {
	if spec.Err != "" {
		return spec.Err
	}
	if _, _, err := queryblock.Plan(spec, s.cfg, s.queryEnv()); err != nil {
		return queryblock.ErrorText(err)
	}
	return ""
}

// runQueryBlock selects a block's notes through the browser's execution path
// and returns them with the block's listing limit.
func (s *snapshot) runQueryBlock(ctx context.Context, spec queryblock.Spec) ([]*vault.Note, int, string) {
	if spec.Err != "" {
		return nil, 0, spec.Err
	}
	env := s.queryEnv()
	plan, sortSpec, err := queryblock.Plan(spec, s.cfg, env)
	if err != nil {
		return nil, 0, queryblock.ErrorText(err)
	}
	if plan.NeedsFiling() {
		env.Filing = s.filingIndex()
	}
	ctx, cancel := context.WithTimeout(ctx, queryBlockBudget)
	defer cancel()
	matched, err := queryblock.Matches(ctx, s.root, s.notes, env, plan, sortSpec)
	if err != nil {
		return nil, 0, queryblock.ErrorText(err)
	}
	return matched, queryblock.Limit(spec, plan), ""
}
