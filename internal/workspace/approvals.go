package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"time"

	"github.com/apv022/crimson/internal/jsonx"
)

// Approval statuses.
const (
	Pending  = "pending"
	Approved = "approved"
	Denied   = "denied"
	Expired  = "expired"
	// Withdrawn by the agent that asked.
	Withdrawn = "withdrawn"
)

// ApprovalTTL is how long a request waits for the owner.
const ApprovalTTL = 24 * time.Hour

// Preview shows the approver what an input contains.
type Preview struct {
	Path      string `json:"path"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Approval is an agent's request waiting for the owner.
type Approval struct {
	ID      string            `json:"id"`
	Created time.Time         `json:"created"`
	Status  string            `json:"status"`
	Actor   string            `json:"actor"` // "agent raygent"
	ActorID string            `json:"actorId,omitempty"`
	Kind    string            `json:"actorKind"`
	Via     string            `json:"via,omitempty"`
	Action  string            `json:"action"`
	Args    json.RawMessage   `json:"args,omitempty"`
	Project string            `json:"project,omitempty"`
	Summary string            `json:"summary"`
	Risk    string            `json:"risk"`
	Inputs  map[string]string `json:"inputs,omitempty"` // path to sha256 as reviewed
	Preview []Preview         `json:"preview,omitempty"`
	// Change says in lines what would be different, in Crimson's words.
	Change []string `json:"change,omitempty"`
	// Request identifies the operation and parameters as reviewed, also those
	// that come from a study or an earlier run.
	Request string          `json:"request,omitempty"`
	Decided time.Time       `json:"decided,omitzero"`
	Run     string          `json:"run,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   string          `json:"error,omitempty"`
	// Owner marks a request for something only the owner may do. Others see that
	// it exists and how it ended, not what it says about the owner's computer.
	Owner bool `json:"owner,omitempty"`
	// Secret is a new token, in the answer to the owner who approved it. It is
	// never saved or published.
	Secret string `json:"secret,omitempty"`
}

const (
	maxApprovals   = 200
	maxPending     = 50
	maxPendingEach = 20
)

func (w *Workspace) approvalsFile() string { return filepath.Join(w.Dir, "approvals.json") }

// loadApprovals reads the queue, which other processes may have changed. The
// caller holds w.amu.
func (w *Workspace) loadApprovals() error {
	var list []*Approval
	err := jsonx.ReadFile(w.approvalsFile(), &list)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	w.approvals = list
	return nil
}

func (w *Workspace) saveApprovalsLocked() error {
	for _, a := range w.approvals {
		a.Secret = ""
	}
	if len(w.approvals) > maxApprovals {
		w.approvals = w.approvals[len(w.approvals)-maxApprovals:]
	}
	return jsonx.WriteFile(w.approvalsFile(), w.approvals, 0o600)
}

func (w *Workspace) expireLocked() {
	for _, a := range w.approvals {
		if a.Status == Pending && time.Since(a.Created) > ApprovalTTL {
			a.Status, a.Decided = Expired, time.Now().UTC()
		}
	}
}

// AddApproval files a new pending request.
func (w *Workspace) AddApproval(a Approval) (*Approval, error) {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	a.ID, a.Status, a.Created = "ap-"+hex.EncodeToString(b), Pending, time.Now().UTC()
	w.amu.Lock()
	defer w.amu.Unlock()
	defer w.lock("approvals")()
	if err := w.loadApprovals(); err != nil {
		return nil, err
	}
	w.expireLocked()
	pending, own := 0, 0
	for _, x := range w.approvals {
		if x.Status == Pending {
			pending++
			if x.Kind == a.Kind && x.ActorID == a.ActorID {
				own++
			}
		}
	}
	// One agent in a loop must not shut out the others.
	if own >= maxPendingEach {
		return nil, fmt.Errorf("%d requests of yours are waiting for the owner already; approval_withdraw takes one back", own)
	}
	if pending >= maxPending {
		return nil, errors.New("too many requests are already waiting for approval")
	}
	w.approvals = append(w.approvals, &a)
	return &a, w.saveApprovalsLocked()
}

// Approvals returns copies, newest first; status "" means all.
func (w *Workspace) Approvals(status string) []Approval {
	w.amu.Lock()
	defer w.amu.Unlock()
	_ = w.loadApprovals()
	w.expireLocked()
	out := []Approval{}
	for _, a := range slices.Backward(w.approvals) {
		if status == "" || a.Status == status {
			out = append(out, *a)
		}
	}
	return out
}

// Approval returns one request.
func (w *Workspace) Approval(id string) (Approval, error) {
	for _, a := range w.Approvals("") {
		if a.ID == id {
			return a, nil
		}
	}
	return Approval{}, fmt.Errorf("no approval %q", id)
}

// Decide marks a pending request approved or denied, once.
func (w *Workspace) Decide(id, status string) (Approval, error) {
	w.amu.Lock()
	defer w.amu.Unlock()
	defer w.lock("approvals")()
	if err := w.loadApprovals(); err != nil {
		return Approval{}, err
	}
	w.expireLocked()
	for _, a := range w.approvals {
		if a.ID != id {
			continue
		}
		if a.Status != Pending {
			return *a, fmt.Errorf("that request was already %s", a.Status)
		}
		a.Status, a.Decided = status, time.Now().UTC()
		return *a, w.saveApprovalsLocked()
	}
	return Approval{}, fmt.Errorf("no approval %q", id)
}

// Withdraw ends every pending request that which picks, and returns them.
func (w *Workspace) Withdraw(which func(*Approval) bool) ([]Approval, error) {
	w.amu.Lock()
	defer w.amu.Unlock()
	defer w.lock("approvals")()
	if err := w.loadApprovals(); err != nil {
		return nil, err
	}
	w.expireLocked()
	var out []Approval
	for _, a := range w.approvals {
		if a.Status == Pending && which(a) {
			a.Status, a.Decided = Withdrawn, time.Now().UTC()
			out = append(out, *a)
		}
	}
	return out, w.saveApprovalsLocked()
}

// Outcome records what happened after an approval.
func (w *Workspace) Outcome(id, run string, result json.RawMessage, errText string) {
	w.amu.Lock()
	defer w.amu.Unlock()
	defer w.lock("approvals")()
	_ = w.loadApprovals()
	for _, a := range w.approvals {
		if a.ID == id {
			a.Run, a.Result, a.Error = run, result, errText
			_ = w.saveApprovalsLocked()
			return
		}
	}
}
