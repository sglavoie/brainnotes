// Package savedviews plans and journals changes to the portable [[views]] section.
package savedviews

import (
	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/vault"
)

type Plan struct {
	config.PatchResult
	Before config.Fingerprint
	Views  []config.SavedView
}

// Prepare validates the query and re-decodes the patched configuration with
// the same local overlay that will be pinned at commit.
func Prepare(cfg *config.Config, sources config.Sources, patch config.ViewPatch) (*Plan, error) {
	if patch.Op == config.PatchUpsert {
		view := queryexpr.ResolveView(patch.View, queryexpr.Env{Root: cfg.Vault, Frontmatter: &cfg.Frontmatter})
		if view.Err != nil {
			return nil, noteops.WrapError(noteops.CodeInvalidRequest, "views: "+view.Err.Error(), view.Err)
		}
	}
	result, err := config.PatchViews(sources.Portable, []config.ViewPatch{patch})
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInvalidRequest, err.Error(), err)
	}
	plan := &Plan{PatchResult: result, Before: sources.Fingerprint(), Views: cfg.Views}
	if result.Changed {
		sources.Portable = result.Patched
		loaded, err := config.DecodeSources(cfg.Vault, cfg.VaultOrigin, sources)
		if err != nil {
			return nil, noteops.WrapError(noteops.CodeInvalidRequest, "views: patched "+config.FileName+" is invalid", err)
		}
		plan.Views = loaded.Views
	}
	return plan, nil
}

func (p *Plan) Commit(root, command string, opts ...journal.RecorderOption) (*journal.Entry, error) {
	if !p.Changed {
		return nil, nil
	}
	path := config.LayerPath(root, config.LayerPortable)
	entry, err := noteops.BeginOperation(root, "views", command, []string{path}, opts...)
	if err != nil {
		return nil, err
	}
	defer entry.Release()
	txn, err := vault.NewFileTxn(root)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "views: open transaction", err)
	}
	local := vault.ExpectMissing()
	if p.Before.LocalPresent {
		local = vault.ExpectHash(p.Before.Local)
	}
	if err := txn.Require(config.LayerPath(root, config.LayerLocal), local); err != nil {
		return nil, noteops.ClassifyTxnError("views: pin local configuration", err)
	}
	if err := txn.Write(path, p.Patched, 0, vault.ExpectHash(p.Before.Portable)); err != nil {
		return nil, noteops.ClassifyTxnError("views: stage configuration", err)
	}
	if err := txn.Commit(entry); err != nil {
		return nil, noteops.ClassifyTxnError("views: write", err)
	}
	return entry.Finalize()
}
