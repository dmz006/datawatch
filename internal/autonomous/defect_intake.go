// Defect intake (autonomous.defect_intake_automation): when an Automaton is
// filed with kind bug and the setting names an Automation, the filing is
// offered to that Automation's bugs stage. The offer goes through the
// DefectIntake interface so a fake can stand in for the daemon adapter;
// cmd/datawatch/main.go installs the real one over the Automation's
// member insert (Manager.InsertMember, automation_insert.go), where it
// lands as a held PendingInsert on a non-draft Automation (operator
// approves) or as a member at once on a draft.
//
// The outcome of the intake — offered, not_configured, skipped or error —
// is recorded on the Automaton itself (PRD.DefectIntake) so the surfaces
// can show it. The setting names an Automation explicitly; when it is
// empty the filing is recorded not_configured and nothing is offered.
// Manager never guesses an Automation.

package autonomous

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Defect intake outcomes recorded on the filed Automaton (PRD.DefectIntake).
const (
	// DefectIntakeOffered — the defect was offered to the named Automation.
	DefectIntakeOffered = "offered"
	// DefectIntakeNotConfigured — autonomous.defect_intake_automation is
	// empty: nothing is offered (Manager never guesses an Automation).
	DefectIntakeNotConfigured = "not_configured"
	// DefectIntakeSkipped — filed Automaton is not a kind bug: intake only
	// handles bug filings.
	DefectIntakeSkipped = "skipped"
	// DefectIntakeError — the offer was attempted and failed; the message
	// carries the cause.
	DefectIntakeError = "error"
)

// defectIntakeOfferTimeout bounds one Offer call so a slow or wedged
// intake implementation can never hold the filing path hostage.
const defectIntakeOfferTimeout = 30 * time.Second

// DefectIntakeRecord is the recorded outcome of the defect intake for one
// filed Automaton. Surfaces read it off the Automaton (PRD.DefectIntake);
// a nil record means the intake path never ran for it.
type DefectIntakeRecord struct {
	// Outcome is one of DefectIntakeOffered, DefectIntakeNotConfigured,
	// DefectIntakeSkipped or DefectIntakeError.
	Outcome string `json:"outcome"`
	// Automation is the name of the Automation the setting named (empty for
	// a not_configured record).
	Automation string `json:"automation,omitempty"`
	// Message carries the offer failure for an error record.
	Message string `json:"message,omitempty"`
	// Kept across re-records, a success included, so the retry limit cannot start over.
	Attempts int       `json:"attempts,omitempty"`
	At       time.Time `json:"at"`
	// An offer that went through but could not be saved; held so this process never repeats it.
	unsavedOffer *DefectIntakeRecord
}

// Defect is what the intake sees of the filed Automaton: enough to place
// it, nothing it must not. Id is the Automaton's ID — the offer is
// idempotent per it.
type Defect struct {
	ID         string // the Automaton (PRD) ID
	Title      string
	Kind       string // PRDKindBug when filed as a defect
	Summary    string // the filed spec
	ProjectDir string
}

// DefectIntake places a filed defect with the Automation that takes defect
// intake. Implementations must be safe to call more than once per defect
// ID — Manager already de-duplicates the call (see intakeDefect), and the
// daemon adapter's duplicate insert is additionally refused by the
// Automation store itself.
type DefectIntake interface {
	Offer(ctx context.Context, d Defect) error
}

// SetDefectIntake installs the defect intake implementation; nil disables
// offers (a kind-bug filing with the Automation named then records the
// outcome as an error naming the missing intake). Guarded by m.mu.
func (m *Manager) SetDefectIntake(fi DefectIntake) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.defectIntake = fi
}

// DefectIntake returns the installed intake implementation (nil = none).
func (m *Manager) DefectIntake() DefectIntake {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.defectIntake
}

// SetDefectIntakeAutomation names the Automation this installation takes
// defect intake on (autonomous.defect_intake_automation), in the live
// Manager config mirror like PriorityByKind. Empty clears it: filings are
// then recorded not_configured and nothing is offered — never guess an
// Automation. Guarded by m.mu.
func (m *Manager) SetDefectIntakeAutomation(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.DefectIntakeAutomation = strings.TrimSpace(name)
}

// SetDefectFiledHook installs fn, which is told of each filed bug once its
// intake outcome is recorded. Nil removes it.
func (m *Manager) SetDefectFiledHook(fn func(Defect)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.defectFiled = fn
}

func (m *Manager) tellDefectFiled(prd *PRD) {
	m.mu.Lock()
	fn := m.defectFiled
	m.mu.Unlock()
	if fn == nil || EffectiveKind(prd, nil) != PRDKindBug || closedWorkStatus(prd.Status) {
		return
	}
	fn(Defect{ID: prd.ID, Title: prd.Title, Kind: PRDKindBug, Summary: prd.Spec, ProjectDir: prd.ProjectDir})
}

// DefectIntakeAutomation returns the named Automation (already trimmed)
// from the live config mirror.
func (m *Manager) DefectIntakeAutomation() string {
	cfg := m.Config()
	return strings.TrimSpace(cfg.DefectIntakeAutomation)
}

// intakeDefect is the defect-filing hook: it decides the outcome for the
// filed Automaton, offers it when due and records the outcome on the
// record (PRD.DefectIntake) with a save either way, so the surfaces can
// show what happened. It never fails the filing: the outcome — including
// an offer error and its message — lands on the record instead.
func (m *Manager) intakeDefect(prd *PRD) {
	if prd == nil {
		return
	}
	defer m.tellDefectFiled(prd)
	if rec := m.offerDefect(prd); rec != nil {
		m.recordDefectIntake(prd, rec.Outcome, rec.Automation, rec.Message)
	}
}

func (m *Manager) offerDefect(prd *PRD) *DefectIntakeRecord {
	// A defect with a known parent starts from the parent's setup. Creation
	// paths that set a parent have done this already (inheritFromParent is
	// once per child), so this covers a defect whose parent was set another way.
	// A child that joined its parent's Automation is not offered elsewhere.
	if prd.ParentPRDID != "" {
		if parent, ok := m.store.GetPRD(prd.ParentPRDID); ok {
			m.inheritFromParent(prd, parent, childExplicit{})
		}
		if m.automations != nil && EffectiveKind(prd, nil) == PRDKindBug {
			if owner := m.automations.OwnerOf(prd.ID); owner != "" {
				return newDefectIntakeRecord(DefectIntakeSkipped, m.DefectIntakeAutomation(), "already a member of Automation "+owner+" through its parent")
			}
		}
	}
	// Intake only handles bug filings; anything else is skipped whatever
	// the setting says.
	if EffectiveKind(prd, nil) != PRDKindBug {
		return newDefectIntakeRecord(DefectIntakeSkipped, m.DefectIntakeAutomation(), "")
	}
	name := m.DefectIntakeAutomation()
	if name == "" {
		return newDefectIntakeRecord(DefectIntakeNotConfigured, "", "")
	}
	// Idempotent per defect ID: once this filing was offered, a repeated
	// intake pass (re-entry, a caller retrying the filing path) must not
	// offer it again — the Automation store would refuse the duplicate
	// insert anyway, and the error must not clobber the offered record.
	if rec := prd.DefectIntake; rec != nil && rec.Outcome == DefectIntakeOffered {
		return nil
	}
	fi := m.DefectIntake()
	if fi == nil {
		return newDefectIntakeRecord(DefectIntakeError, name, "no defect intake is installed")
	}
	defect := Defect{
		ID:         prd.ID,
		Title:      prd.Title,
		Kind:       EffectiveKind(prd, nil),
		Summary:    prd.Spec,
		ProjectDir: prd.ProjectDir,
	}
	ctx, cancel := context.WithTimeout(context.Background(), defectIntakeOfferTimeout)
	defer cancel()
	if err := fi.Offer(ctx, defect); err != nil {
		return newDefectIntakeRecord(DefectIntakeError, name, err.Error())
	}
	return newDefectIntakeRecord(DefectIntakeOffered, name, "")
}

// recordDefectIntake writes the outcome onto the Automaton record and
// persists it (a persistence failure is logged the same way the other
// best-effort CreatePRD updates are; the outcome is already set on the
// in-memory record the caller holds).
func (m *Manager) recordDefectIntake(prd *PRD, outcome, automation, message string) {
	rec := newDefectIntakeRecord(outcome, automation, message)
	m.store.WithLock(func() {
		rec.countAfter(prd.DefectIntake)
		prd.DefectIntake = rec
		prd.UpdatedAt = rec.At
	})
	_ = m.store.SavePRD(prd)
}

func newDefectIntakeRecord(outcome, automation, message string) *DefectIntakeRecord {
	return &DefectIntakeRecord{Outcome: outcome, Automation: automation, Message: message, At: time.Now()}
}

func (r *DefectIntakeRecord) countAfter(prev *DefectIntakeRecord) {
	if prev != nil {
		r.Attempts = prev.Attempts
	}
	if r.Outcome == DefectIntakeError {
		r.Attempts++
	}
}

func (m *Manager) saveDefectIntake(prd *PRD, rec *DefectIntakeRecord) error {
	var prev *DefectIntakeRecord
	m.store.WithLock(func() { prev, prd.DefectIntake = prd.DefectIntake, rec })
	err := m.store.SavePRD(prd)
	if err == nil {
		return nil
	}
	m.store.WithLock(func() { prd.DefectIntake = prev })
	// The error may be another record's: write the old one back, now or when the store retries.
	_ = m.store.SavePRD(prd)
	return fmt.Errorf("save defect intake record of %s: %w", prd.ID, err)
}

// The attempt is saved as failed before the offer, so the limit holds if the result cannot be saved.
func (m *Manager) retryDefectIntake(prd *PRD, prev DefectIntakeRecord) error {
	pending := prev
	pending.Attempts++
	pending.At = time.Now()
	if err := m.saveDefectIntake(prd, &pending); err != nil {
		return err
	}
	rec := m.offerDefect(prd)
	if rec == nil {
		return nil
	}
	rec.countAfter(&prev)
	err := m.saveDefectIntake(prd, rec)
	if err != nil && rec.Outcome == DefectIntakeOffered {
		m.store.WithLock(func() { pending.unsavedOffer = rec })
	}
	return err
}

// RetryFailedDefectIntakes does nothing without a positive maxAttempts and wait: neither has a default.
// A save error ends the pass; retried lists only the offers whose result was saved.
func (m *Manager) RetryFailedDefectIntakes(since, now time.Time, maxAttempts int, wait time.Duration) (retried, exhausted []string, err error) {
	if maxAttempts <= 0 || wait <= 0 {
		return nil, nil, nil
	}
	var failed []*PRD
	for _, prd := range m.store.ListPRDs() {
		m.store.WithLock(func() {
			if rec := prd.DefectIntake; rec != nil && rec.Outcome == DefectIntakeError && prd.CreatedAt.After(since) {
				failed = append(failed, prd)
			}
		})
	}
	for _, prd := range failed {
		var rec DefectIntakeRecord
		m.store.WithLock(func() { rec = *prd.DefectIntake })
		if rec.unsavedOffer != nil {
			if err := m.saveDefectIntake(prd, rec.unsavedOffer); err != nil {
				return retried, exhausted, err
			}
			continue
		}
		if rec.Attempts >= maxAttempts {
			exhausted = append(exhausted, prd.ID)
			continue
		}
		if now.Sub(rec.At) < wait {
			continue
		}
		if err := m.retryDefectIntake(prd, rec); err != nil {
			return retried, exhausted, err
		}
		retried = append(retried, prd.ID)
	}
	return retried, exhausted, nil
}
