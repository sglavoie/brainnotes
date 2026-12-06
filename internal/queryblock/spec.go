// Package queryblock parses and runs live query blocks: a fenced code block
// whose info string is `bn-query` lists, at read time, the notes its query
// selects. The browser renders the result and the language server reports a
// block's errors and match count, both through this package, so a block that
// fails or matches in one fails or matches the same way in the other. See
// docs/internals/home-triage.md for the syntax.
package queryblock

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// Info is the fence info string that marks a query block.
	Info = "bn-query"
	// DefaultLimit and MaxLimit bound the listed notes.
	DefaultLimit = 50
	MaxLimit     = 200
)

// Spec is one parsed block.
type Spec struct {
	Expr  string
	View  string
	Sort  string
	Title string
	Limit int
	// Err is a parse failure reported in place of a result.
	Err string
}

// Parse reads a block body. Lines spelled `sort:`, `limit:`, `title:` or
// `view:` are options; every other non-blank line is part of the query
// expression, joined with spaces.
func Parse(body string) Spec {
	spec := Spec{Limit: DefaultLimit}
	var exprLines []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if key, value, isOption := Option(line); isOption {
			spec.applyOption(key, value)
			continue
		}
		exprLines = append(exprLines, line)
	}
	spec.Expr = strings.Join(exprLines, " ")
	spec.checkQuery()
	return spec
}

// HasOwnLimit reports whether the block wrote limit: itself. The parser fills
// the default in, so a view's stored limit applies only when the block left it
// at the default.
func (spec Spec) HasOwnLimit() bool {
	return spec.Limit != DefaultLimit
}

// applyOption records one option line on spec.
func (spec *Spec) applyOption(key, value string) {
	switch key {
	case "sort":
		spec.Sort = SortSpelling(value)
	case "title":
		spec.Title = value
	case "view":
		spec.View = value
	case "limit":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			spec.Err = fmt.Sprintf("limit must be a whole number from 1 to %d, got %q", MaxLimit, value)
			return
		}
		spec.Limit = min(n, MaxLimit)
	}
}

// SortSpelling accepts the spelling a person writes in a note,
// "modified desc", beside the CLI's "modified:desc" and "-modified": a trailing
// word asc or desc becomes the colon suffix ParseSort reads.
func SortSpelling(value string) string {
	fields := strings.Fields(value)
	if len(fields) == 2 {
		switch strings.ToLower(fields[1]) {
		case "asc", "desc", "ascending", "descending":
			return fields[0] + ":" + strings.ToLower(fields[1])
		}
	}
	return value
}

// checkQuery refuses a block with neither a query nor a view, or with both.
func (spec *Spec) checkQuery() {
	if spec.Err != "" {
		return
	}
	switch {
	case spec.Expr == "" && spec.View == "":
		spec.Err = "this block has no query: write an expression, or view: followed by a saved view's name"
	case spec.Expr != "" && spec.View != "":
		spec.Err = "write either a query or view:, not both"
	}
}

// Option reports whether a trimmed block line is an option line, and splits it.
func Option(line string) (key, value string, ok bool) {
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return "", "", false
	}
	key = strings.ToLower(strings.TrimSpace(line[:colon]))
	switch key {
	case "sort", "limit", "title", "view":
		return key, strings.TrimSpace(line[colon+1:]), true
	}
	return "", "", false
}
