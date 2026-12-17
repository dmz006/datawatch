package autonomous

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

const (
	planLinkWarningDoneFile = "plan_link_warning.done"
	planLinkAlertTitle      = "Automaton not linked to a plan"
	planLinkSummaryTitle    = "Automata not linked to a plan"
)

// PlanLinkFindingState is what the warning needs to know of a finding's state.
type PlanLinkFindingState int

// Finding states: a person's wontfix or duplicate is Dismissed.
const (
	PlanLinkFindingOpen PlanLinkFindingState = iota
	PlanLinkFindingFixed
	PlanLinkFindingDismissed
)

// PlanLinkFinding is the kept finding about one Automaton.
type PlanLinkFinding struct {
	Ref      string
	State    PlanLinkFindingState
	Attached bool
}

// PlanLinkUnclosed is a finding nobody has closed, with the text it now carries.
type PlanLinkUnclosed struct{ Ref, Title, Body string }

// PlanLinkWarningHooks is how the warning reaches the plan records.
type PlanLinkWarningHooks struct {
	// Enabled is false while plan records are off: then nothing is raised.
	Enabled func() bool
	Linked  func(automatonID string) bool
	// Find looks the finding up by its exact title in every project.
	Find     func(title string) (PlanLinkFinding, bool, error)
	Create   func(project, title, body string) (ref string, err error)
	Attach   func(ref, automatonID string) error
	SetFixed func(ref string, fixed bool) error
	Unclosed func() []PlanLinkUnclosed
	Dismiss  func(ref string) error
}

type planLinkWarning struct {
	// mu keeps one finding per Automaton: it is held from the lookup to the create.
	mu    sync.Mutex
	hooks PlanLinkWarningHooks
}

type planLinkSubject struct{ id, name, project string }

// planLinkWarner returns the wired warning, nil while unwired or plan records are off.
func (m *Manager) planLinkWarner() *planLinkWarning {
	m.mu.Lock()
	w := m.planWarn
	m.mu.Unlock()
	if w == nil || !w.hooks.Enabled() {
		return nil
	}
	return w
}

func (m *Manager) planLinkSubjects() []planLinkSubject {
	prds := m.store.ListPRDs()
	copies := make([]*PRD, 0, len(prds))
	m.readLocked(func() {
		for _, p := range prds {
			c := *p
			copies = append(copies, &c)
		}
	})
	var automations []*Automation
	if m.automations != nil {
		automations = m.automations.List()
	}
	idx := NewAutomatonProjectIndex(copies, automations, m.configuredProjectDirs())
	out := make([]planLinkSubject, 0, len(copies))
	for _, p := range copies {
		if !p.IsTemplate {
			out = append(out, planLinkSubject{id: p.ID, name: inheritTitle(p), project: idx.Of(p.ID).Project})
		}
	}
	return out
}

func planLinkTitle(id string) string {
	return "Automaton " + id + " is not linked to a plan"
}

func planLinkBodyEnd(id string) string {
	return fmt.Sprintf("(%s) is not linked to a plan.\n\nAttach it with: %s", id, planLinkAttachCommand(id))
}

// A finding a person rewrote is theirs, so only the pass's own title and closing text count.
func planLinkWroteAbout(f PlanLinkUnclosed) (string, bool) {
	id := strings.TrimSuffix(strings.TrimPrefix(f.Title, "Automaton "), " is not linked to a plan")
	return id, f.Title == planLinkTitle(id) && strings.HasSuffix(f.Body, planLinkBodyEnd(id))
}

// automatonDeleted needs the record file gone too: a record that does not parse is skipped at load.
func (m *Manager) automatonDeleted(id string) bool {
	if _, ok := m.store.GetPRD(id); ok {
		return false
	}
	_, err := os.Stat(filepath.Join(m.store.recordsDir(), recordName(id)+".json"))
	return errors.Is(err, os.ErrNotExist)
}

func (m *Manager) closeDeletedPlanLinks(w *planLinkWarning) error {
	// An empty store may be one that did not load.
	if len(m.store.ListPRDs()) == 0 {
		return nil
	}
	var errs []error
	for _, f := range w.hooks.Unclosed() {
		if id, ours := planLinkWroteAbout(f); ours && m.automatonDeleted(id) {
			if err := w.hooks.Dismiss(f.Ref); err != nil {
				errs = append(errs, fmt.Errorf("automaton %s: %w", id, err))
			}
		}
	}
	return errors.Join(errs...)
}

func planLinkAttachCommand(id string) string {
	return "datawatch plan attach <plan> --automaton " + id
}

func (w *planLinkWarning) reconcile(a planLinkSubject, linked bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	title := planLinkTitle(a.id)
	f, found, err := w.hooks.Find(title)
	if err != nil {
		return err
	}
	if linked {
		if found && f.State == PlanLinkFindingOpen {
			return w.hooks.SetFixed(f.Ref, true)
		}
		return nil
	}
	if !found {
		if a.project == "" {
			return nil
		}
		body := fmt.Sprintf("Automaton %q ", a.name) + planLinkBodyEnd(a.id)
		ref, err := w.hooks.Create(a.project, title, body)
		if err != nil || ref == "" {
			return err
		}
		return w.hooks.Attach(ref, a.id)
	}
	if f.State == PlanLinkFindingDismissed {
		return nil
	}
	// A pass that stopped between create and attach is finished here.
	if !f.Attached {
		if err := w.hooks.Attach(f.Ref, a.id); err != nil {
			return err
		}
	}
	if f.State == PlanLinkFindingFixed {
		return w.hooks.SetFixed(f.Ref, false)
	}
	return nil
}

// CheckPlanLinks brings every Automaton's finding in line with the plan links.
// Its first clean run also raises one alert with the count of unlinked Automata.
func (m *Manager) CheckPlanLinks() (err error) {
	w := m.planLinkWarner()
	if w == nil {
		return nil
	}
	defer func() { err = errors.Join(err, m.closeDeletedPlanLinks(w)) }()
	marker := filepath.Join(m.store.dir, planLinkWarningDoneFile)
	_, statErr := os.Stat(marker)
	firstRun := errors.Is(statErr, os.ErrNotExist)
	unlinked, failed := 0, 0
	var firstErr error
	for _, a := range m.planLinkSubjects() {
		linked := w.hooks.Linked(a.id)
		if !linked {
			unlinked++
		}
		if err := w.reconcile(a, linked); err != nil {
			failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("automaton %s: %w", a.id, err)
			}
		}
	}
	if firstErr != nil {
		return fmt.Errorf("%d finding(s) not written, first: %w", failed, firstErr)
	}
	if !firstRun {
		return nil
	}
	// The marker goes first: a crash here can lose the summary, never repeat it.
	done, _ := json.Marshal(map[string]any{"done_at": time.Now().UTC(), "unlinked": unlinked})
	if err := os.WriteFile(marker, done, 0o600); err != nil {
		return fmt.Errorf("done marker: %w", err)
	}
	if sink := m.AlertSink(); sink != nil && unlinked > 0 {
		sink(alerts.ExternalNotice(alerts.LevelWarn, planLinkSummaryTitle, fmt.Sprintf(
			"%d Automata are not linked to a plan. Attach each with: %s. Nothing is held.",
			unlinked, planLinkAttachCommand("<id>"))))
	}
	return nil
}

func (m *Manager) warnNewUnlinked(id string) {
	w := m.planLinkWarner()
	if w == nil || w.hooks.Linked(id) {
		return
	}
	for _, a := range m.planLinkSubjects() {
		if a.id != id {
			continue
		}
		if err := w.reconcile(a, false); err != nil {
			log.Printf("[autonomous] plan link warning: automaton %s: %v", id, err)
		}
		if sink := m.AlertSink(); sink != nil {
			sink(alerts.ExternalNotice(alerts.LevelWarn, planLinkAlertTitle, fmt.Sprintf("Automaton %q (%s) is not linked to a plan. Attach it with: %s",
				a.name, a.id, planLinkAttachCommand(a.id))))
		}
		return
	}
}
