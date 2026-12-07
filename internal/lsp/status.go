package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sglavoie/brainnotes/internal/checkpoint"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/vaultsyncd"
)

// vaultStatus is what a client shows in its status bar: whether the vault
// takes writes at all, whether a checkpoint is holding it still, and where
// synchronization has got to. Every part is read without a lock and without
// writing anything, so asking is always safe.
type vaultStatus struct {
	Root string `json:"root"`
	// Writable is false when the storage-location guard refuses every write
	// (Darwin File Provider storage). There is no override.
	Writable bool `json:"writable"`
	// Refused is the guard's reason when Writable is false.
	Refused    string          `json:"refused,omitempty"`
	Checkpoint *checkpointView `json:"checkpoint,omitempty"`
	Sync       syncView        `json:"sync"`
	// Summary is one sentence for a status bar.
	Summary string `json:"summary"`
}

type checkpointView struct {
	Reason   string `json:"reason,omitempty"`
	Deadline string `json:"deadline,omitempty"`
}

type syncView struct {
	Enrolled    bool     `json:"enrolled"`
	Headline    string   `json:"headline,omitempty"`
	States      []string `json:"states"`
	NeedsPerson bool     `json:"needsPerson"`
	Problems    []string `json:"problems,omitempty"`
}

// handleStatus answers bn/status.
func (s *Server) handleStatus(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.vaultStatus(ctx), nil
}

func (s *Server) vaultStatus(ctx context.Context) vaultStatus {
	root := s.ws.root()
	st := vaultStatus{Root: root, Writable: true, Sync: syncView{States: []string{}}}
	if reason := writesRefused(root); reason != "" {
		st.Writable, st.Refused = false, reason
	}
	if cp, err := checkpoint.Status(root); err == nil && cp.Blocking {
		view := &checkpointView{Reason: cp.Reason}
		if !cp.Deadline.IsZero() {
			view.Deadline = cp.Deadline.Format(time.RFC3339)
		}
		st.Checkpoint = view
	}
	if sync, err := vaultsyncd.Read(ctx, root, vaultsyncd.ReadOptions{}); err == nil {
		st.Sync = syncViewOf(sync)
	}
	st.Summary = st.summary()
	return st
}

func syncViewOf(status *vaultsyncd.Status) syncView {
	v := syncView{Enrolled: status.Enrolled, NeedsPerson: status.NeedsPerson(), States: []string{}}
	if status.Enrolled {
		v.Headline = string(status.Headline())
	}
	for _, state := range status.States {
		v.States = append(v.States, string(state))
	}
	for _, p := range status.Problems {
		v.Problems = append(v.Problems, p.Subject+": "+p.Detail)
	}
	return v
}

func (st vaultStatus) summary() string {
	switch {
	case !st.Writable:
		return "Read only: " + st.Refused
	case st.Checkpoint != nil:
		msg := "Checkpoint holding the vault; writes wait for it"
		if st.Checkpoint.Reason != "" {
			msg += " (" + st.Checkpoint.Reason + ")"
		}
		return msg
	case st.Sync.NeedsPerson:
		return fmt.Sprintf("Sync needs attention: %s", st.Sync.Headline)
	case st.Sync.Enrolled:
		return "Sync: " + st.Sync.Headline
	}
	return "Writable"
}

// writesRefused is the storage-location guard's reason for refusing every
// write to the vault, or "". The guard reads; it creates nothing.
func writesRefused(root string) string {
	if err := vault.GuardMutation(root); err != nil {
		return err.Error()
	}
	return ""
}

// disabledReason is set on every code action while the vault refuses
// writes: each one is a write, and offering it would only end in the
// guard's refusal.
type disabledReason struct {
	Reason string `json:"reason"`
}

// disableWrites marks actions disabled when the vault refuses writes.
func (s *Server) disableWrites(actions []codeAction) []codeAction {
	reason := writesRefused(s.ws.root())
	if reason == "" {
		return actions
	}
	for i := range actions {
		actions[i].Disabled = &disabledReason{Reason: "this vault takes no writes: " + reason}
	}
	return actions
}
