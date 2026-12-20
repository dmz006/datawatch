package main

import (
	"errors"
	"fmt"
	"path/filepath"

	auditpkg "github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm/scratch"
	"github.com/dmz006/datawatch/internal/ownership"
	planrecordspkg "github.com/dmz006/datawatch/internal/planrecords"
)

// With no ledger set every registration does nothing, so a failed open only warns.
func wireOwnershipLedger(cfg *config.Config, encKey []byte, auditLog *auditpkg.Log) {
	opts := ownership.Options{Machine: cfg.Hostname}
	if auditLog != nil {
		opts.Audit = func(action, subject string, details map[string]any) {
			actor, _ := details["actor"].(string)
			_ = auditLog.Write(auditpkg.Entry{Actor: actor, Action: action, Subject: subject, Details: details})
		}
	}
	ledger, err := ownership.Open(expandHome(cfg.DataDir), encKey, opts)
	if err != nil {
		fmt.Printf("[warn] ownership ledger is off: %v\n", err)
		return
	}
	scratch.SetCleanupMode(func() string { return cfg.Autonomous.Automation.EffectiveCleanupMode() })
	ownership.SetDefault(ledger)
}

type ownershipFindingStore struct {
	records  *planrecordspkg.Store
	projects map[string]config.ProjectConfigEntry
}

func wireOwnershipFindings(cfg *config.Config, records *planrecordspkg.Store) {
	if records == nil {
		return
	}
	autonomous.SetOwnershipFindingWriter(ownershipFindingStore{records: records, projects: cfg.Projects})
}

func (s ownershipFindingStore) project(repository string) (string, error) {
	for alias, p := range s.projects {
		if repository != "" && filepath.Clean(p.Dir) == filepath.Clean(repository) {
			return alias, nil
		}
	}
	if len(s.projects) == 1 {
		for alias := range s.projects {
			return alias, nil
		}
	}
	return "", errors.New("no registered project holds " + repository)
}

func (s ownershipFindingStore) Open() ([]autonomous.OwnershipFinding, error) {
	recs, _ := s.records.List(planrecordspkg.Filter{
		Kind:   planrecordspkg.KindFinding,
		States: []planrecordspkg.State{planrecordspkg.StateOpen, planrecordspkg.StateTriaged},
		Limit:  planrecordspkg.MaxLimit,
	})
	out := make([]autonomous.OwnershipFinding, 0, len(recs))
	for _, r := range recs {
		out = append(out, autonomous.OwnershipFinding{Title: r.Title, Body: r.Body})
	}
	return out, nil
}

func (s ownershipFindingStore) Raise(f autonomous.OwnershipFinding) error {
	project, err := s.project(f.Repository)
	if err != nil {
		return err
	}
	_, err = s.records.Create(planrecordspkg.Record{
		Kind: planrecordspkg.KindFinding, Project: project, Actor: "ownership-reconcile",
		Title: f.Title, Body: f.Body,
	})
	var clash *planrecordspkg.ErrTitleConflict
	if !errors.As(err, &clash) {
		return err
	}
	if !planrecordspkg.IsClosed(clash.Existing.Kind, clash.Existing.State) {
		return nil
	}
	open := planrecordspkg.StateOpen
	_, err = s.records.Update(clash.Existing.ID, planrecordspkg.Patch{State: &open, Actor: "ownership-reconcile"})
	return err
}

func (s ownershipFindingStore) Close(f autonomous.OwnershipFinding) error {
	recs, _ := s.records.List(planrecordspkg.Filter{
		Kind:   planrecordspkg.KindFinding,
		States: []planrecordspkg.State{planrecordspkg.StateOpen, planrecordspkg.StateTriaged},
		Limit:  planrecordspkg.MaxLimit,
	})
	fixed := planrecordspkg.StateFixed
	var errs []error
	for _, r := range recs {
		if planrecordspkg.NormTitle(r.Title) != planrecordspkg.NormTitle(f.Title) {
			continue
		}
		if _, err := s.records.Update(r.ID, planrecordspkg.Patch{State: &fixed, Actor: "ownership-reconcile"}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
