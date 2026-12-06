package lsp

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// document is one file the editor has open, holding the editor's text rather
// than what is on disk.
type document struct {
	uri     string
	path    string
	version int
	text    string
}

// documents is the set of open documents. generation counts every change, so
// the workspace can tell whether its snapshot still reflects the editor.
type documents struct {
	byPath     map[string]*document
	generation int
}

func newDocuments() *documents {
	return &documents{byPath: make(map[string]*document)}
}

func (d *documents) open(uri string, version int, text string) *document {
	path, ok := uriToPath(uri)
	if !ok {
		return nil
	}
	doc := &document{uri: uri, path: path, version: version, text: text}
	d.byPath[path] = doc
	d.generation++
	return doc
}

// change applies content changes. The server asks for full synchronization,
// so each change carries the whole text; a ranged change from a client that
// ignored that is applied against the current text all the same.
func (d *documents) change(uri string, version int, changes []contentChange) *document {
	doc := d.get(uri)
	if doc == nil {
		return nil
	}
	for _, c := range changes {
		if c.Range == nil {
			doc.text = c.Text
			continue
		}
		li := newLineIndex(doc.text)
		start, end := li.offset(c.Range.Start), li.offset(c.Range.End)
		if start > end {
			start, end = end, start
		}
		doc.text = doc.text[:start] + c.Text + doc.text[end:]
	}
	doc.version = version
	d.generation++
	return doc
}

func (d *documents) close(uri string) {
	if path, ok := uriToPath(uri); ok {
		delete(d.byPath, path)
		d.generation++
	}
}

func (d *documents) get(uri string) *document {
	path, ok := uriToPath(uri)
	if !ok {
		return nil
	}
	return d.byPath[path]
}

func (d *documents) byFilePath(path string) *document {
	return d.byPath[filepath.Clean(path)]
}

func (d *documents) all() []*document {
	out := make([]*document, 0, len(d.byPath))
	for _, doc := range d.byPath {
		out = append(out, doc)
	}
	return out
}

// uriToPath converts a file:// URI to a clean absolute path. Any other scheme
// (an untitled buffer, a diff view) is not a vault file.
func uriToPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		p = strings.TrimPrefix(p, "/")
	}
	if p == "" {
		return "", false
	}
	return filepath.Clean(filepath.FromSlash(p)), true
}

func pathToURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}
