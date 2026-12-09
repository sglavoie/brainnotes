package propworkbench

import (
	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/properties"
	"github.com/sglavoie/brainnotes/internal/schema"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// applyPropertyRepair runs the shared schema repair planner and keeps only the
// action for the requested property. Skips are advisory: they explain what
// repair deliberately would not touch.
func applyPropertyRepair(front *frontmatter.Map, key string, fm *config.FrontmatterConfig) ([]noteops.PreviewChange, []Blocker, bool, error) {
	result := schema.PlanRepairs(front, fm.Properties)

	var blockers []Blocker
	for _, skip := range result.Skips {
		if skip.Property != key {
			continue
		}
		blockers = append(blockers, Blocker{
			Property: key,
			Kind:     BlockerRepairSkip,
			Detail:   skip.Kind + ": " + skip.Detail,
		})
	}

	for _, action := range result.Actions {
		if action.Property != key {
			continue
		}
		schema.ApplyRepairAction(front, action, fm.Properties)
		return []noteops.PreviewChange{
			noteops.FrontmatterChange(key, true, action.OldValue, true, action.NewValue),
		}, blockers, true, nil
	}
	return nil, blockers, false, nil
}

// replacePropertyValue swaps every occurrence of the matched logical value for
// replacement. Matching is by classified kind and text — the exact pair the
// workbench displayed — so the browser and the server agree on what the user
// selected without either side guessing at Go-native equality.
//
// It also reports the kind of every value in the result: a replaced element
// takes the requested kind and a kept element keeps its current one, which is
// what lets the caller restore the timestamp spelling that Set drops.
func replacePropertyValue(front *frontmatter.Map, req Mutation, replacement any) (any, []properties.Kind, bool) {
	current, ok := properties.ClassifyProperty(front, req.Property)
	if !ok {
		return nil, nil, false
	}
	if !current.IsList() {
		return replacement, []properties.Kind{req.Value.Kind}, req.matches(current) && !req.retainedTarget(current)
	}
	items, ok := front.GetList(req.Property)
	if !ok || len(items) != len(current.Items) {
		return nil, nil, false
	}
	return replaceListItems(items, current.Items, req, replacement)
}

func sameValue(item properties.Value, typed properties.TypedValue) bool {
	return item.Kind == typed.Kind && item.Text == typed.Text
}

func (req Mutation) matches(item properties.Value) bool {
	if req.Match != nil {
		return sameValue(item, *req.Match)
	}
	for _, source := range req.Sources {
		if sameValue(item, source) {
			return true
		}
	}
	return false
}

// A target may itself be among the merge sources. Keep a note that already
// holds only that target out of the preview and transaction.
func (req Mutation) retainedTarget(item properties.Value) bool {
	return len(req.Sources) > 0 && sameValue(item, *req.Value)
}

func replaceListItems(items []any, values []properties.Value, req Mutation, replacement any) (any, []properties.Kind, bool) {
	next := make([]any, 0, len(items))
	kinds := make([]properties.Kind, 0, len(items))
	changed, seenTarget := false, false
	for i, item := range values {
		raw, kind := items[i], item.Kind
		matched := req.matches(item) && !req.retainedTarget(item)
		if matched {
			raw, kind, changed = replacement, req.Value.Kind, true
		}
		// A merge coalesces the selected elements and an existing target in place.
		if len(req.Sources) > 0 && (matched || req.retainedTarget(item)) {
			if seenTarget {
				continue
			}
			seenTarget = true
		}
		next = append(next, raw)
		kinds = append(kinds, kind)
	}
	return next, kinds, changed
}

// planPropertyConfigRename retargets the property's definition block. A rename
// onto a declared name is a collision, never a merge.
func planPropertyConfigRename(root, configPath, property, newName string, fm *config.FrontmatterConfig) (*ConfigChange, *Blocker, error) {
	if _, declared := fm.Definition(property); !declared {
		return nil, nil, nil
	}
	if _, taken := fm.Definition(newName); taken {
		return nil, &Blocker{
			Property: newName,
			Kind:     BlockerConfigConflict,
			Detail:   newName + " is already declared in " + config.FileName,
		}, nil
	}

	sources, localPin, err := ReadConfigSources(root)
	if err != nil {
		return nil, nil, err
	}
	source := sources.Portable
	result, err := config.PatchProperties(source, []config.PropertyPatch{{
		Op:     config.PatchRename,
		Key:    property,
		NewKey: newName,
	}})
	if err != nil {
		return nil, &Blocker{
			Property: newName,
			Kind:     BlockerConfigConflict,
			Detail:   err.Error(),
		}, nil
	}
	if !result.Changed {
		return nil, nil, nil
	}

	props := make(map[string]config.PropertyDefinition, len(fm.Properties))
	for name, def := range fm.Properties {
		if name == property {
			props[newName] = def
			continue
		}
		props[name] = def
	}
	return &ConfigChange{
		AbsPath:    configPath,
		SourceHash: vault.HashBytes(source),
		Data:       result.Patched,
		Diff:       result.Diff,
		Properties: props,
		Local:      localPin,
	}, nil, nil
}

// projectPropertyViolations counts the violations of the named properties
// across the whole vault, before and after the plan. Notes the plan rewrites
// are counted from their planned frontmatter; every other note is counted as it
// stands, so a definition change is measured against the notes it will govern.
func projectPropertyViolations(notes NoteSet, before, after map[string]config.PropertyDefinition, keys []string, overrides map[string]*frontmatter.Map) Projection {
	interesting := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if key != "" {
			interesting[key] = struct{}{}
		}
	}

	var projection Projection
	for relPath, note := range notes.Notes {
		front, err := note.Front()
		if err != nil || front == nil {
			continue
		}
		tallyPropertyViolations(&projection.Before, front, relPath, before, interesting)

		afterFront := front
		if override, ok := overrides[relPath]; ok {
			afterFront = override
		}
		tallyPropertyViolations(&projection.After, afterFront, relPath, after, interesting)
	}
	return projection
}

func tallyPropertyViolations(totals *ViolationTotals, front *frontmatter.Map, relPath string, props map[string]config.PropertyDefinition, interesting map[string]struct{}) {
	counted := false
	for _, violation := range schema.ValidateNote(front, relPath, props) {
		if _, ok := interesting[violation.Property]; !ok {
			continue
		}
		switch violation.Kind {
		case "missing":
			totals.Missing++
		case "type":
			totals.Type++
		case "value":
			totals.Value++
		}
		if !counted {
			totals.Notes++
			counted = true
		}
	}
}
