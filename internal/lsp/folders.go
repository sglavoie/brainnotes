package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
)

// Workspace folders. One server serves one vault: the one `bn lsp` resolved
// at startup. An editor window can hold other folders beside it, so a
// Markdown file outside the vault gets no bn features at all, rather than
// diagnostics that judge its links against a vault it is not part of, and a
// folder that does not overlap the vault is named once in a warning.

type workspaceFoldersChange struct {
	Event struct {
		Added   []workspaceFolder `json:"added"`
		Removed []workspaceFolder `json:"removed"`
	} `json:"event"`
}

func (s *Server) didChangeWorkspaceFolders(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[workspaceFoldersChange](params)
	if err != nil {
		return nil, err
	}
	removed := map[string]bool{}
	for _, f := range p.Event.Removed {
		removed[f.URI] = true
	}
	kept := s.client.folders[:0]
	for _, f := range s.client.folders {
		if !removed[f.URI] {
			kept = append(kept, f)
		}
	}
	s.client.folders = append(kept, p.Event.Added...)
	s.warnForeignFolders(p.Event.Added)
	return nil, nil
}

// warnForeignFolders names the folders that neither hold the vault nor sit
// inside it.
func (s *Server) warnForeignFolders(folders []workspaceFolder) {
	root := s.ws.root()
	for _, f := range folders {
		path, ok := uriToPath(f.URI)
		if !ok {
			continue
		}
		path = s.ws.canonical(path)
		if s.overlapsVault(path) {
			continue
		}
		s.showMessage(messageWarning, fmt.Sprintf(
			"bn lsp serves the vault at %s; %s is outside it, so its Markdown files get no Brain Notes features. Run another bn lsp for another vault.",
			root, path))
	}
}

func (s *Server) overlapsVault(dir string) bool {
	root := s.ws.root()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return dir == root || within(root, dir) || within(dir, root)
}

// inVault reports whether a document belongs to the served vault.
func (s *Server) inVault(path string) bool {
	return within(s.ws.root(), s.ws.canonical(path))
}
