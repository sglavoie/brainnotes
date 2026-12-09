package propworkbench

import (
	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// LayerPin is one configuration file as a mutation found it.
//
// Absence is a pinned state like any other: an overlay that did not exist when
// the write was planned is required to still not exist when it commits, because
// a file created in between can override any key the plan relied on.
type LayerPin struct {
	Path string
	// Hash is the SHA-256 of the file's bytes, and empty when Present is false.
	Hash    string
	Present bool
}

// Expectation is the transaction precondition for this layer.
func (p LayerPin) Expectation() vault.FileExpectation {
	if !p.Present {
		return vault.ExpectMissing()
	}
	return vault.ExpectHash(p.Hash)
}

// ConfigPin names the exact configuration a mutation was validated against —
// both layers, because brainnotes.local.toml overrides whatever it assigns and
// can be created, edited, or deleted with brainnotes.toml untouched. Every
// config-sensitive write carries the pin into its transaction, which verifies
// both files again at the commit boundary, so a note can never be written under
// declarations that were replaced after the write was planned.
type ConfigPin struct {
	Portable   LayerPin
	Local      LayerPin
	Generation int64
}

// tracked reports whether the pin names files the server reloads from. A server
// built without a readable brainnotes.toml has nothing to pin: that file is the
// vault-root marker, so without it there is no vault to locate an overlay in
// either.
func (p ConfigPin) tracked() bool { return p.Portable.Path != "" && p.Portable.Hash != "" }

// Layers lists every configuration file the pin requires, in a fixed order.
func (p ConfigPin) Layers() []LayerPin {
	if !p.tracked() {
		return nil
	}
	layers := []LayerPin{p.Portable}
	if p.Local.Path != "" {
		layers = append(layers, p.Local)
	}
	return layers
}

// ReadConfigSources reads both configuration layers for a planner about to patch
// one of them, and pins the overlay it read.
//
// It reads from disk rather than taking the published bytes because a plan's
// preconditions have to name what is on disk now. Both layers come back together
// because patched brainnotes.toml bytes only have a meaning in company with the
// overlay that overrides them.
func ReadConfigSources(root string) (config.Sources, LayerPin, error) {
	sources, err := config.ReadSources(root)
	if err != nil {
		// Either layer can be the unreadable one, and the wrapped error names the
		// path, so naming a file here would be a guess that can contradict it.
		return config.Sources{}, LayerPin{}, noteops.WrapError(
			noteops.CodeInternal, "config: read the vault configuration", err)
	}
	pin := LayerPin{
		Path:    config.LayerPath(root, config.LayerLocal),
		Present: sources.LocalPresent(),
	}
	if pin.Present {
		pin.Hash = vault.HashBytes(sources.Local)
	}
	return sources, pin, nil
}
