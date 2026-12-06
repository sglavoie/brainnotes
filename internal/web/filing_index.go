package web

import (
	"github.com/sglavoie/brainnotes/internal/filing"
)

// filingIndex returns the Home reachability index for snapshot under the
// published configuration, cached by snapshot serial and config generation.
// It never returns nil: an index with Home unset or missing reports nothing as
// unfiled rather than failing the request.
func (s *Server) filingIndex(snapshot vaultSnapshot) *filing.Index {
	cfg, status := s.configState.publication()
	opts := filing.OptionsFromConfig(cfg)
	opts.Root = s.vault.Root
	return s.state.filingIndexFor(snapshot, opts, status.Generation)
}
