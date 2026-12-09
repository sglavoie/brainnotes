package propworkbench

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/properties"
)

// Action names one note-mutation action the workbench can request.
type Action string

const (
	Set          Action = "set"
	Unset        Action = "unset"
	ReplaceValue Action = "replace_value"
	Rename       Action = "rename_property"
	Repair       Action = "repair"
)

// ValueOp names one immediate single-note edit. Both are safe: a
// replacement of a known value and an addition to a list.
type ValueOp string

const (
	Replace ValueOp = "replace"
	ListAdd ValueOp = "list_add"
)

// SchemaOp names one definition-only change to brainnotes.toml.
// Renaming is deliberately absent: a rename also touches notes, so it is a
// note-mutation action and there is exactly one way to request it.
type SchemaOp string

const (
	Upsert SchemaOp = "upsert"
	Delete SchemaOp = "delete"
)

// Mutation is a multi-note property change. It is always
// previewed before it can be applied.
type Mutation struct {
	Action   Action                 `json:"action"`
	Property string                 `json:"property"`
	NewName  string                 `json:"new_name"`
	Notes    []string               `json:"notes"`
	Value    *properties.TypedValue `json:"value"`
	Match    *properties.TypedValue `json:"match"`
	// Sources is the set of typed values to coalesce in a vault-wide merge.
	Sources []properties.TypedValue `json:"-"`
}

// ValueEdit is one immediate single-note edit, guarded by the note
// hash the browser rendered.
type ValueEdit struct {
	OperationID  string                 `json:"operation_id,omitempty"`
	Note         string                 `json:"note"`
	Property     string                 `json:"property"`
	Op           ValueOp                `json:"op"`
	ExpectedHash string                 `json:"expected_hash"`
	Value        *properties.TypedValue `json:"value"`
}

// SchemaEdit is one definition change to brainnotes.toml.
type SchemaEdit struct {
	Op         SchemaOp    `json:"op"`
	Property   string      `json:"property"`
	Definition *Definition `json:"definition"`
}

// Definition is the transport form of a property definition.
type Definition struct {
	Type     config.PropertyKind `json:"type"`
	Items    config.PropertyKind `json:"items"`
	Required bool                `json:"required"`
	Allowed  []string            `json:"allowed"`
}

func (d Definition) definition() config.PropertyDefinition {
	return config.PropertyDefinition{
		Type:     d.Type,
		Items:    d.Items,
		Required: d.Required,
		Allowed:  append([]string(nil), d.Allowed...),
	}
}

func (req Mutation) Normalized() (Mutation, error) {
	return req.normalize(false)
}

func (req Mutation) normalize(vaultWide bool) (Mutation, error) {
	out := req
	out.Property = strings.TrimSpace(req.Property)
	out.NewName = strings.TrimSpace(req.NewName)
	out.Notes = normalizePropertyNoteSelection(req.Notes)

	if out.Property == "" {
		return Mutation{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: property is required")
	}
	if !vaultWide && len(out.Notes) == 0 {
		return Mutation{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: no notes selected")
	}

	if err := out.validateAction(); err != nil {
		return Mutation{}, err
	}
	return out, nil
}

func (req Mutation) validateAction() error {
	switch req.Action {
	case Set:
		if req.Value == nil {
			return noteops.Errorf(noteops.CodeInvalidRequest, "properties: set requires a value")
		}
	case Unset, Repair:
	case ReplaceValue:
		if (req.Match == nil && len(req.Sources) == 0) || req.Value == nil {
			return noteops.Errorf(noteops.CodeInvalidRequest, "properties: replace_value requires match and value")
		}
	case Rename:
		return req.validateRename()
	default:
		return noteops.Errorf(noteops.CodeInvalidRequest, "properties: unsupported action %q", string(req.Action))
	}
	return nil
}

// normalizePropertyNoteSelection cleans, deduplicates, and sorts the selection
// so a preview and its apply describe the same notes in the same order no
// matter how the browser ordered them.
func normalizePropertyNoteSelection(notes []string) []string {
	out := make([]string, 0, len(notes))
	seen := make(map[string]struct{}, len(notes))
	for _, note := range notes {
		relPath := normalizeNotePath(note)
		if relPath == "" {
			continue
		}
		if _, ok := seen[relPath]; ok {
			continue
		}
		seen[relPath] = struct{}{}
		out = append(out, relPath)
	}
	sort.Strings(out)
	return out
}

// normalizeNotePath renders a requested note as a clean, slash-form
// vault-relative path. An absolute or parent-escaping path is rejected here by
// returning the empty string; containment is verified again when the path is
// resolved against the snapshot.
func normalizeNotePath(note string) string {
	trimmed := strings.TrimSpace(filepath.ToSlash(note))
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/") {
		return ""
	}
	cleaned := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(trimmed)), "./")
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return cleaned
}

func normalizeAllowed(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func (req SchemaEdit) Normalized() (SchemaEdit, error) {
	req.Property = strings.TrimSpace(req.Property)
	if req.Property == "" {
		return SchemaEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: property is required")
	}
	switch req.Op {
	case Upsert:
		if req.Definition == nil {
			return SchemaEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: upsert requires a definition")
		}
		normalized := *req.Definition
		normalized.Allowed = normalizeAllowed(normalized.Allowed)
		req.Definition = &normalized
	case Delete:
		req.Definition = nil
	default:
		return SchemaEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: unsupported op %q", string(req.Op))
	}
	return req, nil
}

func (req ValueEdit) Normalized() (ValueEdit, error) {
	req.Note = normalizeNotePath(req.Note)
	req.Property = strings.TrimSpace(req.Property)
	req.ExpectedHash = strings.TrimSpace(req.ExpectedHash)
	if req.Note == "" {
		return ValueEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: note is required")
	}
	if req.Property == "" {
		return ValueEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: property is required")
	}
	if req.ExpectedHash == "" {
		return ValueEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: expected_hash is required")
	}
	if req.Value == nil {
		return ValueEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: value is required")
	}
	switch req.Op {
	case Replace, ListAdd:
	default:
		return ValueEdit{}, noteops.Errorf(noteops.CodeInvalidRequest, "properties: unsupported op %q", string(req.Op))
	}
	return req, nil
}

func (req Mutation) validateRename() error {
	if req.NewName == "" {
		return noteops.Errorf(noteops.CodeInvalidRequest, "properties: rename_property requires new_name")
	}
	if req.NewName == req.Property {
		return noteops.Errorf(noteops.CodeInvalidRequest, "properties: rename_property requires a different name")
	}
	return nil
}
