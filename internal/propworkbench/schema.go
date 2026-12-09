package propworkbench

import (
	"reflect"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// SchemaPlan is a definition-only change to brainnotes.toml. It never
// carries note rewrites: repairing the notes a new definition now flags is a
// separate action the user launches after reviewing its own preview.
type SchemaPlan struct {
	Plan
	Op       SchemaOp
	Affected int
}

func (p *SchemaPlan) FileStates() []FileState {
	if p == nil || p.Config == nil {
		return []FileState{}
	}
	return p.Config.FileStates()
}

func (plan *SchemaPlan) CheckReceipt(generation int64, preview Revision) error {
	if generation != preview.Generation || plan.Config == nil || !reflect.DeepEqual(plan.FileStates(), preview.Files) {
		return noteops.Errorf(noteops.CodePreviewStale, "properties: %s changed since the preview", config.FileName)
	}
	return nil
}

// PlanSchema patches the configuration in memory, re-decodes it so the
// projected violations are measured against definitions the loader accepted,
// and counts the notes the change would govern.
func PlanSchema(root string, notes NoteSet, cfg *config.Config, configPath string, req SchemaEdit) (*SchemaPlan, error) {
	req, err := req.Normalized()
	if err != nil {
		return nil, err
	}
	if !noteops.ValidFrontmatterKey(req.Property) {
		return nil, noteops.Errorf(noteops.CodeInvalidKey, "properties: invalid property name %q (allowed: letters, digits, '_', '-')", req.Property)
	}
	_, declared := cfg.Frontmatter.Definition(req.Property)
	if req.Op == Delete && !declared {
		return nil, noteops.Errorf(noteops.CodeNotFound, "properties: %s is not declared in %s", req.Property, config.FileName)
	}

	sources, localPin, err := ReadConfigSources(root)
	if err != nil {
		return nil, err
	}
	source := sources.Portable

	result, err := config.PatchProperties(source, []config.PropertyPatch{req.patch()})
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInvalidRequest, err.Error(), err)
	}

	plan := &SchemaPlan{
		Op:       req.Op,
		Plan:     Plan{Property: req.Property},
		Affected: countNotesWithProperty(notes, req.Property),
	}
	afterProps := cfg.Frontmatter.Properties
	if result.Changed {
		// Re-decoded as the layered pair rather than as the patched file alone,
		// so the projected definitions are the ones the loader would accept in
		// this vault — overlay included — rather than the ones brainnotes.toml
		// would mean on its own.
		patched := config.Sources{Portable: result.Patched, Local: sources.Local}
		loaded, err := config.DecodeSources(cfg.Vault, cfg.VaultOrigin, patched)
		if err != nil {
			return nil, noteops.WrapError(noteops.CodeInvalidRequest, "properties: patched "+config.FileName+" is invalid", err)
		}
		afterProps = loaded.Frontmatter.Properties
		plan.Config = &ConfigChange{
			AbsPath:    configPath,
			SourceHash: vault.HashBytes(source),
			Data:       result.Patched,
			Diff:       result.Diff,
			Properties: afterProps,
			Local:      localPin,
		}
	}

	plan.Projection = projectPropertyViolations(notes, cfg.Frontmatter.Properties, afterProps, []string{req.Property}, nil)
	return plan, nil
}

func countNotesWithProperty(notes NoteSet, property string) int {
	count := 0
	for _, note := range notes.Notes {
		front, err := note.Front()
		if err != nil || front == nil {
			continue
		}
		if front.Has(property) {
			count++
		}
	}
	return count
}

func (req SchemaEdit) patch() config.PropertyPatch {
	patch := config.PropertyPatch{Key: req.Property}
	switch req.Op {
	case Upsert:
		patch.Op = config.PatchUpsert
		patch.Definition = req.Definition.definition()
	case Delete:
		patch.Op = config.PatchDelete
	}

	return patch
}
