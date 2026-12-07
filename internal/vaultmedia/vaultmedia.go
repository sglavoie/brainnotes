// Package vaultmedia decides which vault file a media embed names: the one
// answer the browser (which serves the file) and the language server (which
// completes, previews and checks the embed) share. It never writes.
package vaultmedia

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/query"
)

// privateFiles names the configuration files that are never attachments.
// Both layers are listed: brainnotes.local.toml carries this machine's editor,
// listen address, and agent command, so it is at least as private as the
// portable file beside it.
var privateFiles = []string{config.FileName, config.LocalFileName}

// Private reports whether a vault-relative path is configuration or runtime
// internals, which are never attachments: any dot-component, or a
// configuration file, at any depth.
func Private(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
		for _, private := range privateFiles {
			if strings.EqualFold(part, private) {
				return true
			}
		}
	}
	return false
}

// NormalizeRel turns an embed target into a clean vault-relative slash path,
// refusing empty, dot and dot-dot components.
func NormalizeRel(raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" {
		return "", fmt.Errorf("empty vault-relative path")
	}
	parts := strings.Split(raw, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("invalid vault-relative path %q", raw)
		}
	}
	return strings.Join(parts, "/"), nil
}

// Resolve returns the regular file a vault-relative path names, following
// symlinks only while they stay inside the vault, and refusing private paths
// before and after resolution. ok is false for anything that is not a
// servable attachment.
func Resolve(root, rel string) (string, bool, error) {
	if Private(rel) {
		return "", false, nil
	}
	resolved, ok, err := resolveFile(root, rel)
	if err != nil || !ok {
		return resolved, ok, err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, err
	}
	resolvedRel, err := filepath.Rel(realRoot, resolved)
	if err != nil || Private(filepath.ToSlash(resolvedRel)) {
		return "", false, err
	}
	return resolved, true, nil
}

// ResolveTarget is Resolve for an embed's target as written.
func ResolveTarget(root, target string) (string, string, bool, error) {
	rel, err := NormalizeRel(target)
	if err != nil {
		return "", "", false, nil
	}
	abs, ok, err := Resolve(root, rel)
	return abs, rel, ok, err
}

func resolveFile(root, rel string) (string, bool, error) {
	if root == "" || rel == "" {
		return "", false, nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, fmt.Errorf("resolve vault root %q: %v", root, err)
	}
	candidate := filepath.Join(root, filepath.FromSlash(rel))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("resolve media path %q: %v", candidate, err)
	}
	contained, err := WithinRoot(realRoot, resolved)
	if err != nil {
		return "", false, fmt.Errorf("resolve media containment %q: %v", resolved, err)
	}
	if !contained {
		return "", false, nil
	}
	return regularFile(resolved)
}

// regularFile reports whether a resolved path is a regular file.
func regularFile(resolved string) (string, bool, error) {
	info, err := os.Stat(resolved)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("stat media path %q: %v", resolved, err)
	}
	if !info.Mode().IsRegular() {
		return "", false, nil
	}
	return resolved, true, nil
}

// WithinRoot reports whether path lies inside root.
func WithinRoot(root, path string) (bool, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false, err
	}
	if filepath.IsAbs(rel) {
		return false, nil
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, nil
	}
	return true, nil
}

// List returns the vault-relative paths of the media files in the vault (by
// query.IsMediaTarget's extensions), private paths excluded, sorted, at most
// limit of them.
func List(root string, limit int) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if Private(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || !query.IsMediaTarget(rel) {
			return nil
		}
		out = append(out, rel)
		if len(out) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	sort.Strings(out)
	return out
}
