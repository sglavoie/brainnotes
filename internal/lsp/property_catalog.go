package lsp

import (
	"context"
	"encoding/json"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/properties"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

type propertySummary struct {
	Key        string                    `json:"key"`
	Count      int                       `json:"count"`
	Kinds      []properties.Kind         `json:"kinds"`
	Definition *propworkbench.Definition `json:"definition,omitempty"`
}

func (s *Server) handleProperties(context.Context, json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	catalog := snap.properties()
	out := make([]propertySummary, 0, len(catalog.Properties))
	for _, p := range catalog.Properties {
		// The index counts a repeated list element only once per note.
		row := propertySummary{Key: p.Name, Count: p.NoteCount, Kinds: p.ObservedKinds}
		if d := p.Definition; d != nil {
			row.Definition = &propworkbench.Definition{Type: d.Type, Items: d.Items, Required: d.Required, Allowed: d.Allowed}
		}
		out = append(out, row)
	}
	return out, nil
}

type propertyBucket struct {
	Value properties.Value `json:"value"`
	Count int              `json:"count"`
	Notes []viewNote       `json:"notes"`
}

type valueID struct {
	kind config.PropertyKind
	text string
}

func (s *Server) handlePropertyDetail(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[struct{ Key string }](params)
	if err != nil {
		return nil, err
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	prop, ok := snap.properties().Property(p.Key)
	if !ok {
		return nil, errorf(codeInvalidParams, "unknown property %q", p.Key)
	}
	buckets := make([]propertyBucket, len(prop.Values))
	byValue := make(map[valueID]*propertyBucket, len(buckets))
	for i, v := range prop.Values {
		buckets[i] = propertyBucket{Value: v.Value, Count: v.Notes}
		byValue[valueID{v.Value.Kind, v.Value.Text}] = &buckets[i]
	}
	for _, row := range prop.Rows {
		if !row.Present {
			continue
		}
		note := s.viewNote(row.RelPath, row.Title, "")
		for _, item := range row.Value.Logical() {
			b := byValue[valueID{item.Kind, item.Text}]
			if len(b.Notes) == 0 || b.Notes[len(b.Notes)-1].RelPath != row.RelPath {
				b.Notes = append(b.Notes, note)
			}
		}
	}
	return buckets, nil
}
