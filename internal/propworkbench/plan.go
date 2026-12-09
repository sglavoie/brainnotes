// Package propworkbench plans, previews, and commits vault property and schema edits.
package propworkbench

import (
	"errors"
	"os"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/properties"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// NoteSet indexes notes and their load errors by slash-separated vault-relative path.
type NoteSet struct {
	Notes       map[string]*vault.Note
	ParseErrors map[string]string
}

// Blocker kinds. Every kind except BlockerRepairSkip is fatal: it
// suppresses the receipt, so the whole selection is refused rather than partly
// written.
const (
	BlockerParseError     = "parse_error"
	BlockerNotFound       = "not_found"
	BlockerKeyConflict    = "key_conflict"
	BlockerConfigConflict = "config_conflict"
	BlockerRepairSkip     = "repair_skip"
)

// Blocker is one reason a planned change cannot proceed, or one issue
// the plan deliberately leaves alone.
type Blocker struct {
	RelPath  string `json:"rel_path,omitempty"`
	Property string `json:"property,omitempty"`
	Kind     string `json:"kind"`
	Detail   string `json:"detail"`
}

func (b Blocker) fatal() bool { return b.Kind != BlockerRepairSkip }

// NoteChange is one note the plan will rewrite, pinned to the bytes it
// was planned from.
type NoteChange struct {
	RelPath    string
	AbsPath    string
	SourceHash string
	Data       []byte
	Front      *frontmatter.Map
	Preview    noteops.NotePreview
}

// ConfigChange is the planned rewrite of brainnotes.toml.
type ConfigChange struct {
	AbsPath    string
	SourceHash string
	Data       []byte
	Diff       []config.PatchLine
	Properties map[string]config.PropertyDefinition
	// Local is brainnotes.local.toml as the plan read it. Every key these plans
	// touch is portable, so the overlay is never written — but it decides the
	// value of whatever it assigns, so the patched bytes were re-decoded against
	// it and it is pinned exactly as strictly as the file that is written.
	Local LayerPin
}

// FileStates pins both configuration layers to the bytes the plan was computed
// from. The overlay is listed whether or not it exists: an absent file digests
// to the empty string, so one appearing between preview and apply reads as the
// change it is.
func (p *ConfigChange) FileStates() []FileState {
	if p == nil {
		return nil
	}
	states := []FileState{{
		RelPath: config.FileName,
		AbsPath: p.AbsPath,
		Digest:  p.SourceHash,
	}}
	if p.Local.Path != "" {
		states = append(states, FileState{
			RelPath: config.LocalFileName,
			AbsPath: p.Local.Path,
			Digest:  p.Local.Hash,
		})
	}
	return states
}

// ViolationTotals counts schema violations for the properties a plan
// touches.
type ViolationTotals struct {
	Missing int `json:"missing"`
	Type    int `json:"type"`
	Value   int `json:"value"`
	Notes   int `json:"notes"`
}

// Projection contrasts the violations that exist now with the
// ones the plan would leave behind.
type Projection struct {
	Before ViolationTotals `json:"before"`
	After  ViolationTotals `json:"after"`
}

// Plan is a fully resolved, not-yet-written property change.
type Plan struct {
	Action     Action
	Property   string
	NewName    string
	Selected   int
	Notes      []NoteChange
	Blockers   []Blocker
	Config     *ConfigChange
	Projection Projection
}

func (p *Plan) Blocked() bool {
	if p == nil {
		return true
	}
	for _, blocker := range p.Blockers {
		if blocker.fatal() {
			return true
		}
	}
	return false
}

func (plan *Plan) checkBlockers() error {
	if plan.Blocked() {
		return noteops.Errorf(noteops.CodeConflict, "properties: %s", propertyBlockerSummary(plan.Blockers))
	}
	return nil
}

func (p *Plan) Previews() []noteops.NotePreview {
	out := make([]noteops.NotePreview, 0, len(p.Notes))
	for _, note := range p.Notes {
		out = append(out, note.Preview)
	}
	return out
}

func (p *Plan) FileStates() []FileState {
	states := make([]FileState, 0, len(p.Notes)+1)
	for _, note := range p.Notes {
		states = append(states, FileState{
			RelPath: note.RelPath,
			AbsPath: note.AbsPath,
			Digest:  note.SourceHash,
		})
	}
	return append(states, p.Config.FileStates()...)
}

// PlanMutation resolves a note-mutation request into the exact bytes it would write.
func PlanMutation(root string, notes NoteSet, cfg *config.Config, configPath string, req Mutation) (*Plan, error) {
	return planMutation(root, notes, cfg, configPath, req, false)
}

// PlanVaultMutation selects every note storing the key, including newly matching
// notes on a replan. A declared key can be renamed even in an empty vault.
func PlanVaultMutation(root string, notes NoteSet, cfg *config.Config, configPath string, req Mutation) (*Plan, error) {
	req.Notes = nil
	for path, note := range notes.Notes {
		front, err := note.Front()
		if err != nil {
			return nil, err
		}
		if front != nil && front.Has(req.Property) {
			req.Notes = append(req.Notes, path)
		}
	}
	for path := range notes.ParseErrors {
		req.Notes = append(req.Notes, path)
	}
	return planMutation(root, notes, cfg, configPath, req, true)
}

func planMutation(root string, notes NoteSet, cfg *config.Config, configPath string, req Mutation, vaultWide bool) (*Plan, error) {
	req, err := req.normalize(vaultWide)
	if err != nil {
		return nil, err
	}
	fm := &cfg.Frontmatter
	def, defined := fm.Definition(req.Property)

	plan := &Plan{
		Action:   req.Action,
		Property: req.Property,
		NewName:  req.NewName,
		Selected: len(req.Notes),
	}

	replacement, err := decodePropertyMutationValue(req, def, defined)
	if err != nil {
		return nil, err
	}
	if req.Action == Rename && !noteops.ValidFrontmatterKey(req.NewName) {
		return nil, noteops.Errorf(noteops.CodeInvalidKey, "properties: invalid property name %q (allowed: letters, digits, '_', '-')", req.NewName)
	}

	overrides, err := planPropertyNotes(notes, fm, req, replacement, plan)
	if err != nil {
		return nil, err
	}

	afterProps, err := planPropertyRenameConfig(root, configPath, req, fm, plan)
	if err != nil {
		return nil, err
	}

	keys := []string{req.Property}
	if req.NewName != "" {
		keys = append(keys, req.NewName)
	}
	plan.Projection = projectPropertyViolations(notes, fm.Properties, afterProps, keys, overrides)
	return plan, nil
}

// planPropertyNotes plans every selected note and returns the planned
// frontmatter of each one that changed, keyed by relative path, for the
// projection to be computed against.
//
// A note that cannot be planned becomes a blocker rather than an error: the
// request names a selection, and one unreadable or missing note in it is
// something to report next to the notes that are fine, not a reason to refuse
// the whole mutation.
func planPropertyNotes(
	notes NoteSet,
	fm *config.FrontmatterConfig,
	req Mutation,
	replacement any,
	plan *Plan,
) (map[string]*frontmatter.Map, error) {
	overrides := make(map[string]*frontmatter.Map, len(req.Notes))

	for _, relPath := range req.Notes {
		if detail, ok := notes.ParseErrors[relPath]; ok {
			plan.Blockers = append(plan.Blockers, Blocker{
				RelPath: relPath,
				Kind:    BlockerParseError,
				Detail:  detail,
			})
			continue
		}
		note, ok := notes.Notes[relPath]
		if !ok {
			plan.Blockers = append(plan.Blockers, Blocker{
				RelPath: relPath,
				Kind:    BlockerNotFound,
				Detail:  "note is not in the vault",
			})
			continue
		}

		planned, blockers, err := planPropertyNote(note.Path, relPath, req, fm, replacement)
		if err != nil {
			return nil, err
		}
		plan.Blockers = append(plan.Blockers, blockers...)
		if planned == nil {
			continue
		}
		plan.Notes = append(plan.Notes, *planned)
		overrides[relPath] = planned.Front
	}
	return overrides, nil
}

// planPropertyRenameConfig folds a rename's configuration half into the plan and
// returns the property set the projection has to be computed against — the
// renamed one when the configuration declared the property, and the unchanged
// one otherwise, because a rename of an undeclared property changes notes only.
func planPropertyRenameConfig(
	root string,
	configPath string,
	req Mutation,
	fm *config.FrontmatterConfig,
	plan *Plan,
) (map[string]config.PropertyDefinition, error) {
	if req.Action != Rename {
		return fm.Properties, nil
	}
	configPlan, blocker, err := planPropertyConfigRename(root, configPath, req.Property, req.NewName, fm)
	if err != nil {
		return nil, err
	}
	if blocker != nil {
		plan.Blockers = append(plan.Blockers, *blocker)
	}
	if configPlan == nil {
		return fm.Properties, nil
	}
	plan.Config = configPlan
	return configPlan.Properties, nil
}

// decodePropertyMutationValue validates the requested value once, before any
// note is read, so an invalid value fails the request outright instead of
// becoming a per-note blocker.
func decodePropertyMutationValue(req Mutation, def config.PropertyDefinition, defined bool) (any, error) {
	switch req.Action {
	case Set:
		return properties.ValidateTypedValue(req.Property, *req.Value, def, defined)
	case ReplaceValue:
		if defined && def.IsList() {
			return properties.ValidateTypedListItem(req.Property, *req.Value, def, defined)
		}
		return properties.ValidateTypedValue(req.Property, *req.Value, def, defined)
	default:
		return nil, nil
	}
}

// planPropertyNote reads one note and computes its planned rewrite. It returns
// a nil plan when the note needs no change.
func planPropertyNote(absPath, relPath string, req Mutation, fm *config.FrontmatterConfig, replacement any) (*NoteChange, []Blocker, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, nil, noteops.WrapError(noteops.CodeInternal, "properties: read note", err)
	}
	doc, err := frontmatter.Parse(data)
	if err != nil {
		return nil, []Blocker{{
			RelPath: relPath,
			Kind:    BlockerParseError,
			Detail:  noteops.MessageOf(err),
		}}, nil
	}

	front := &doc.Front
	changes, blockers, changed, err := applyPropertyAction(front, req, fm, replacement)
	if err != nil {
		return nil, nil, err
	}
	for i := range blockers {
		blockers[i].RelPath = relPath
	}
	if !changed {
		return nil, blockers, nil
	}

	next, err := frontmatter.Marshal(doc, fm)
	if err != nil {
		return nil, nil, noteops.WrapError(noteops.CodeInternal, "properties: marshal note", err)
	}
	return &NoteChange{
		RelPath:    relPath,
		AbsPath:    absPath,
		SourceHash: vault.HashBytes(data),
		Data:       next,
		Front:      front,
		Preview:    noteops.NotePreview{RelPath: relPath, Changes: changes},
	}, blockers, nil
}

// applyPropertyAction mutates front in place and reports the preview changes it
// made. front belongs to a document parsed for this plan alone, never to a
// cached snapshot note.
func applyPropertyAction(front *frontmatter.Map, req Mutation, fm *config.FrontmatterConfig, replacement any) ([]noteops.PreviewChange, []Blocker, bool, error) {
	key := req.Property
	before, present := front.Get(key)

	switch req.Action {
	case Set:
		if !properties.WriteTyped(front, key, *req.Value, replacement) {
			return nil, nil, false, nil
		}
		return []noteops.PreviewChange{noteops.FrontmatterChange(key, present, before, true, replacement)}, nil, true, nil

	case Unset:
		if !present {
			return nil, nil, false, nil
		}
		front.Unset(key)
		return []noteops.PreviewChange{noteops.FrontmatterChange(key, true, before, false, nil)}, nil, true, nil

	case ReplaceValue:
		next, kinds, ok := replacePropertyValue(front, req, replacement)
		if !ok {
			return nil, nil, false, nil
		}
		front.Set(key, next)
		properties.RecordTimestampSpelling(front, key, kinds...)
		return []noteops.PreviewChange{noteops.FrontmatterChange(key, true, before, true, next)}, nil, true, nil

	case Rename:
		return renameProperty(front, key, req.NewName, before)

	case Repair:
		return applyPropertyRepair(front, key, fm)
	}
	return nil, nil, false, noteops.Errorf(noteops.CodeInvalidRequest, "properties: unsupported action %q", string(req.Action))
}

func renameProperty(front *frontmatter.Map, key, newName string, before any) ([]noteops.PreviewChange, []Blocker, bool, error) {
	var renamed bool
	var err error
	if front.Has(newName) {
		err = frontmatter.ErrKeyConflict
	} else {
		renamed, err = front.RenameKey(key, newName)
	}
	if errors.Is(err, frontmatter.ErrKeyConflict) {
		return nil, []Blocker{{Property: newName, Kind: BlockerKeyConflict, Detail: "note already has a " + newName + " property"}}, false, nil
	}
	if err != nil {
		return nil, nil, false, noteops.WrapError(noteops.CodeInvalidRequest, "properties: rename property", err)
	}
	if !renamed {
		return nil, nil, false, nil
	}
	return []noteops.PreviewChange{noteops.FrontmatterChange(key, true, before, false, nil), noteops.FrontmatterChange(newName, false, nil, true, before)}, nil, true, nil
}
