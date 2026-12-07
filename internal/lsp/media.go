package lsp

import (
	"fmt"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vaultmedia"
)

const (
	codeMissingMedia = "missing-media"
	// maxMediaFiles bounds the media files the server lists for completion
	// and fixes.
	maxMediaFiles = 5000
	// maxMediaFixes bounds the files a missing-media fix offers.
	maxMediaFixes = 3
)

// imageExts are the media extensions a hover can show as an image.
var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true}

// mediaFiles lists the vault's media files at most once per disk load, shared
// by every snapshot built from it: the walk visits every file, and media is
// not a note the index would report changed.
type mediaFiles struct {
	root  string
	once  sync.Once
	files []string
}

func (m *mediaFiles) list() []string {
	if m == nil {
		return nil
	}
	m.once.Do(func() { m.files = vaultmedia.List(m.root, maxMediaFiles) })
	return m.files
}

// isMediaLink reports whether a link names a media file rather than a note.
func isMediaLink(dl docLink) bool { return query.IsMediaTarget(dl.link.Target) }

// resolveMedia is the file a media link names, by the resolution the
// browser serves embeds with: the target as a vault-relative path.
func (s *snapshot) resolveMedia(dl docLink) (abs, rel string, ok bool) {
	abs, rel, ok, err := vaultmedia.ResolveTarget(s.root, dl.link.Target)
	return abs, rel, ok && err == nil
}

// mediaDiagnostics reports media links the browser could not show: no file
// at that vault-relative path.
func (c *docContext) mediaDiagnostics() []Diagnostic {
	var out []Diagnostic
	for _, dl := range c.links() {
		if !isMediaLink(dl) {
			continue
		}
		if _, _, ok := c.snap.resolveMedia(dl); ok {
			continue
		}
		out = append(out, Diagnostic{
			Range: c.li.rangeOf(dl.start, dl.end), Severity: severityWarning, Code: codeMissingMedia, Source: diagnosticSource,
			Message: fmt.Sprintf("No file at %q in the vault, so the browser shows nothing here", dl.link.Target),
			Data:    mustJSON(retargetData{Raw: dl.link.Raw, Target: dl.link.Target}),
		})
	}
	return out
}

// mediaActions point a missing media link at files with the same name
// elsewhere in the vault, by their vault-relative path.
func (c *docContext) mediaActions(d Diagnostic) []codeAction {
	dl, ok := diagnosticRange(c, d)
	if !ok || !isMediaLink(dl) {
		return nil
	}
	want := strings.ToLower(path.Base(strings.ReplaceAll(dl.link.Target, "\\", "/")))
	var out []codeAction
	for _, rel := range c.snap.media.list() {
		if strings.ToLower(path.Base(rel)) != want || len(out) == maxMediaFixes {
			continue
		}
		out = append(out, c.retargetAction(d, dl, rel, fmt.Sprintf("Change link to %s", dl.link.WithTarget(rel))))
	}
	return out
}

// mediaItems offers the vault's media files as link targets, after notes,
// inserted by vault-relative path, the spelling the browser resolves.
func (s *snapshot) mediaItems(r Range, closing string) []CompletionItem {
	files := s.media.list()
	items := make([]CompletionItem, 0, len(files))
	for i, rel := range files {
		items = append(items, CompletionItem{
			Label:      path.Base(rel),
			Kind:       completionKindFile,
			Detail:     rel,
			SortText:   fmt.Sprintf("~~%05d", i),
			FilterText: rel,
			TextEdit:   &textEdit{Range: r, NewText: rel + closing},
			Data:       mustJSON(completionData{Media: rel}),
		})
	}
	return items
}

// mediaHover shows an image inline, and the path and size of any other file.
func (c *docContext) mediaHover(dl docLink) *hover {
	r := c.li.rangeOf(dl.start, dl.end)
	abs, rel, ok := c.snap.resolveMedia(dl)
	if !ok {
		return &hover{Contents: markdown(fmt.Sprintf("No file at `%s` in the vault", dl.link.Target)), Range: &r}
	}
	return &hover{Contents: markdown(mediaPreview(abs, rel)), Range: &r}
}

// mediaPreview is a file's path and size, and an image inline.
func mediaPreview(abs, rel string) string {
	var b strings.Builder
	size := ""
	if info, err := os.Stat(abs); err == nil {
		size = " · " + humanSize(info.Size())
	}
	fmt.Fprintf(&b, "`%s`%s\n\n", rel, size)
	if imageExts[strings.ToLower(path.Ext(rel))] {
		alt := strings.NewReplacer("[", "", "]", "").Replace(path.Base(rel))
		fmt.Fprintf(&b, "![%s](%s)\n", alt, pathToURI(abs))
	}
	return b.String()
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
