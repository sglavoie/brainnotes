package lsp

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sglavoie/brainnotes/internal/template"
)

// routesTable is the brainnotes.toml table whose keys are `bn new` template
// names and whose values are the folders those notes go to.
const routesTable = "new.routes"

var tomlTableLine = regexp.MustCompile(`^\s*\[\s*([^\]]+?)\s*\]\s*(#.*)?$`)

// isVaultConfig reports whether path is the vault's brainnotes.toml.
func (s *Server) isVaultConfig(path string) bool {
	return s.ws.canonical(path) == filepath.Join(s.ws.root(), "brainnotes.toml")
}

// configCompletion completes template names as keys of [new.routes] in
// brainnotes.toml, leaving out templates that already have a route.
func (s *Server) configCompletion(doc *document, pos Position) (any, error) {
	li := newLineIndex(doc.text)
	offset := li.offset(pos)
	lineStart := strings.LastIndexByte(doc.text[:offset], '\n') + 1
	typed := doc.text[lineStart:offset]
	if strings.ContainsAny(typed, "=[#") || tomlTableAt(doc.text, lineStart) != routesTable {
		return nil, nil
	}
	names, err := template.List(s.ws.cfg)
	if err != nil {
		return nil, err
	}
	routed := s.ws.cfg.New.Routes
	r := li.rangeOf(lineStart+len(typed)-len(strings.TrimLeft(typed, " \t")), offset)
	var cands []candidate
	for _, name := range names {
		if _, done := routed[name]; !done {
			cands = append(cands, candidate{value: name, kind: completionKindKeyword, detail: "bn new template"})
		}
	}
	return completionList{Items: items(cands, r, func(cd candidate) string { return tomlKey(cd.value) + " = \"" })}, nil
}

// tomlTableAt is the table header in force at offset, "" before any.
func tomlTableAt(text string, offset int) string {
	table := ""
	forEachLine(text, 0, offset, func(_ int, line string) {
		if m := tomlTableLine.FindStringSubmatch(line); m != nil {
			table = strings.Join(strings.Fields(m[1]), "")
		}
	})
	return table
}

var bareTOMLKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// tomlKey spells a template name as a TOML key, quoted when it is not bare.
func tomlKey(name string) string {
	if bareTOMLKey.MatchString(name) {
		return name
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
}
