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

// PlanValueEdit prepares a hash-guarded edit of one existing note.
func PlanValueEdit(notes map[string]*vault.Note, req ValueEdit, fm *config.FrontmatterConfig) (*Plan, error) {
	req, err := req.Normalized()
	if err != nil {
		return nil, err
	}
	note, ok := notes[req.Note]
	if !ok {
		return nil, noteops.Errorf(noteops.CodeNotFound, "properties: %s is not in the vault", req.Note)
	}
	change, err := planValueNote(note.Path, req, fm)
	if err != nil {
		return nil, err
	}
	plan := &Plan{Action: Set, Property: req.Property, Selected: 1}
	if change != nil {
		plan.Notes = []NoteChange{*change}
	}
	return plan, nil
}

// planValueNote reads the note, enforces the expected hash, and returns
// its planned rewrite, or nil when the edit is already satisfied.
func planValueNote(absPath string, req ValueEdit, fm *config.FrontmatterConfig) (*NoteChange, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "properties: read note", err)
	}
	sourceHash := vault.HashBytes(data)
	if vault.ExpectHash(req.ExpectedHash).SHA256 != sourceHash {
		return nil, noteops.Errorf(noteops.CodeConflict, "properties: %s changed since it was loaded", req.Note)
	}
	doc, err := frontmatter.Parse(data)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInvalidRequest, "properties: parse note", err)
	}

	front := &doc.Front
	change, err := req.apply(front, fm)
	if err != nil || change == nil {
		return nil, err
	}

	next, err := frontmatter.Marshal(doc, fm)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "properties: marshal note", err)
	}
	return &NoteChange{
		RelPath:    req.Note,
		AbsPath:    absPath,
		SourceHash: sourceHash,
		Data:       next,
		Front:      front,
		Preview:    noteops.NotePreview{RelPath: req.Note, Changes: []noteops.PreviewChange{*change}},
	}, nil
}

func (req ValueEdit) apply(front *frontmatter.Map, fm *config.FrontmatterConfig) (*noteops.PreviewChange, error) {
	def, defined := fm.Definition(req.Property)
	before, present := front.Get(req.Property)

	if req.Op == Replace {
		if !present {
			return nil, noteops.Errorf(noteops.CodeConflict, "properties: %s does not have a %s property", req.Note, req.Property)
		}
		decoded, err := properties.ValidateTypedValue(req.Property, *req.Value, def, defined)
		if err != nil {
			return nil, err
		}
		if !properties.WriteTyped(front, req.Property, *req.Value, decoded) {
			return nil, nil
		}
		change := noteops.FrontmatterChange(req.Property, true, before, true, decoded)
		return &change, nil
	}

	item, err := properties.ValidateTypedListItem(req.Property, *req.Value, def, defined)
	if err != nil {
		return nil, err
	}
	added, err := front.ListAdd(req.Property, item)
	if err != nil {
		if errors.Is(err, frontmatter.ErrNotAList) {
			return nil, noteops.Errorf(noteops.CodeConflict, "properties: %s is not a list in %s", req.Property, req.Note)
		}
		return nil, noteops.WrapError(noteops.CodeInternal, "properties: add list item", err)
	}
	if !added {
		return nil, nil
	}
	list, _ := front.GetList(req.Property)
	properties.RecordListItemTimestampSpelling(front, req.Property, len(list)-1, req.Value.Kind)
	after, _ := front.Get(req.Property)
	change := noteops.FrontmatterChange(req.Property, present, before, true, after)
	return &change, nil
}
