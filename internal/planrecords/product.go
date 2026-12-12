package planrecords

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

type RelationKind string

const (
	RelationParity      RelationKind = "parity"
	RelationIntegration RelationKind = "integration"
	RelationDependsOn   RelationKind = "depends_on"
)

// Relation is data only: nothing in the daemon acts on it.
type Relation struct {
	FromProject string       `json:"from_project"`
	ToProject   string       `json:"to_project"`
	Kind        RelationKind `json:"kind"`
	Note        string       `json:"note,omitempty"`
}

type ProductPatch struct {
	Title       *string
	Goal        *string
	Projects    *[]string
	RoadmapPlan *string
	Relations   *[]Relation
	Actor       string
}

func (r *Record) validateProduct() error {
	if r.Project != "" || r.State != "" {
		return invalid("a product has no single project and no state")
	}
	if NormTitle(r.Title) == "" {
		return invalid("title is required")
	}
	if runesOver(r.Title, MaxTitleRunes) {
		return invalid("title longer than %d characters", MaxTitleRunes)
	}
	if runesOver(r.ID, MaxIDRunes) || !idRe.MatchString(r.ID) {
		return invalid("id must be lower-case letters, digits and hyphens (max %d)", MaxIDRunes)
	}
	if runesOver(r.Goal, MaxGoalRunes) {
		return invalid("goal longer than %d characters", MaxGoalRunes)
	}
	if err := validateRefList("projects", r.Projects); err != nil {
		return err
	}
	for _, p := range r.Projects {
		if runesOver(p, MaxProjectRunes) || !projectRe.MatchString(p) {
			return invalid("project must be a registered project alias (letters, digits, . _ -; max %d)", MaxProjectRunes)
		}
	}
	if len(r.Relations) > MaxLinks {
		return invalid("too many relations (max %d)", MaxLinks)
	}
	for _, rel := range r.Relations {
		switch rel.Kind {
		case RelationParity, RelationIntegration, RelationDependsOn:
		default:
			return invalid("relation kind must be %s, %s or %s, got %q", RelationParity, RelationIntegration, RelationDependsOn, rel.Kind)
		}
		for _, p := range []string{rel.FromProject, rel.ToProject} {
			if !slices.Contains(r.Projects, p) {
				return invalid("a relation names project %q, which is not in the product", p)
			}
		}
		if rel.FromProject == rel.ToProject {
			return invalid("a relation names two different projects")
		}
		if runesOver(rel.Note, MaxReasonRunes) {
			return invalid("relation note longer than %d characters", MaxReasonRunes)
		}
	}
	return r.validateArchive()
}

func (s *Store) loadProducts() {
	dir := filepath.Join(s.root, string(KindProduct))
	entries, err := os.ReadDir(dir)
	if err != nil {
		s.skip(dir, err)
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		rec, err := s.readFile(p)
		switch {
		case err != nil:
			s.skip(p, err)
		case rec.Kind != KindProduct || rec.UID+".json" != e.Name():
			s.skip(p, fmt.Errorf("kind or uid does not match the file location"))
		default:
			s.products[rec.UID] = &rec
		}
	}
}

func (s *Store) productLocked(ref string) (Record, error) {
	ref = strings.TrimSpace(ref)
	if r, ok := s.products[ref]; ok {
		return r.clone(), nil
	}
	for _, r := range s.products {
		if r.ID == ref {
			return r.clone(), nil
		}
	}
	for _, r := range s.products {
		if NormTitle(r.Title) == NormTitle(ref) {
			return r.clone(), nil
		}
	}
	return Record{}, ErrNotFound
}

func (s *Store) productIDLocked(title, uid string) string {
	base := slugify(title, 40)
	if base == "" {
		base = string(KindProduct)
	}
	taken := func(id string) bool {
		for _, r := range s.products {
			if r.ID == id {
				return true
			}
		}
		return false
	}
	id, compact := base, strings.ReplaceAll(uid, "-", "")
	for n := 4; taken(id) && n <= len(compact); n += 2 {
		id = base + "-" + compact[:n]
	}
	return id
}

func (s *Store) patchProductLocked(r *Record, p ProductPatch) ([]string, error) {
	var changed []string
	if p.Title != nil {
		if t := strings.TrimSpace(*p.Title); t != r.Title {
			r.Title = t
			changed = append(changed, "title")
		}
	}
	if p.Goal != nil && *p.Goal != r.Goal {
		r.Goal = *p.Goal
		changed = append(changed, "goal")
	}
	if p.Projects != nil {
		var next []string
		for _, name := range *p.Projects {
			next = append(next, strings.TrimSpace(name))
		}
		if !slices.Equal(next, r.Projects) {
			r.Projects = next
			changed = append(changed, "projects")
		}
	}
	if p.Relations != nil {
		next := append([]Relation(nil), *p.Relations...)
		if !slices.Equal(next, r.Relations) {
			r.Relations = next
			changed = append(changed, "relations")
		}
	}
	if p.RoadmapPlan != nil {
		ref := strings.TrimSpace(*p.RoadmapPlan)
		// An unchanged link is not rechecked, so a later change of that plan never blocks other edits.
		if ref != "" && ref != r.RoadmapPlan {
			plan, err := s.planLocked(ref)
			if err != nil {
				return nil, fmt.Errorf("roadmap_plan %q: %w", ref, err)
			}
			if plan.PlanKind != PlanKindRelease {
				return nil, invalid("roadmap_plan must be a release plan; %q is not one", plan.ID)
			}
			if plan.Archived {
				return nil, invalid("roadmap_plan %q is archived", plan.ID)
			}
			ref = plan.UID
		}
		if ref != r.RoadmapPlan {
			r.RoadmapPlan = ref
			changed = append(changed, "roadmap_plan")
		}
	}
	return changed, nil
}

// An archived product keeps its projects, as an archived plan keeps its links.
func (s *Store) saveProductLocked(rec Record) error {
	if err := rec.validate(); err != nil {
		return err
	}
	for uid, other := range s.products {
		if uid == rec.UID {
			continue
		}
		if NormTitle(other.Title) == NormTitle(rec.Title) {
			return &ErrTitleConflict{Title: rec.Title, Existing: other.clone()}
		}
		for _, p := range rec.Projects {
			if slices.Contains(other.Projects, p) {
				return &ErrLinkConflict{Kind: "project", ID: p, Holder: other.ID}
			}
		}
	}
	if err := s.writeFile(rec); err != nil {
		return fmt.Errorf("planrecords: write %s: %w", rec.ID, err)
	}
	stored := rec.clone()
	s.products[rec.UID] = &stored
	return nil
}

// The store knows no project registry: the caller checks that the projects are registered.
func (s *Store) CreateProduct(p ProductPatch) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := Record{Kind: KindProduct, UID: uuid.NewString()}
	if _, err := s.patchProductLocked(&rec, p); err != nil {
		return Record{}, err
	}
	rec.ID = s.productIDLocked(rec.Title, rec.UID)
	rec.CreatedAt = s.now().Format(time.RFC3339)
	rec.UpdatedAt = rec.CreatedAt
	if err := s.saveProductLocked(rec); err != nil {
		return Record{}, err
	}
	s.audit(AuditCreated, rec, nil, p.Actor)
	return rec.clone(), nil
}

func (s *Store) GetProduct(ref string) (Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.productLocked(ref)
}

func (s *Store) ListProducts(scope ArchiveScope) []Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Record{}
	for _, r := range s.products {
		if scope.allows(r.Archived) {
			out = append(out, r.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool { return NormTitle(out[i].Title) < NormTitle(out[j].Title) })
	return out
}

func (s *Store) UpdateProduct(ref string, p ProductPatch) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := s.productLocked(ref)
	if err != nil {
		return Record{}, err
	}
	changed, err := s.patchProductLocked(&next, p)
	if err != nil {
		return Record{}, err
	}
	if len(changed) == 0 {
		return next, nil
	}
	s.touch(&next)
	if err := s.saveProductLocked(next); err != nil {
		return Record{}, err
	}
	s.audit(AuditUpdated, next, map[string]any{"changed": changed}, p.Actor)
	return next.clone(), nil
}

func (s *Store) ArchiveProduct(ref, reason, actor string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := s.productLocked(ref)
	if err != nil || next.Archived {
		return next, err
	}
	s.touch(&next)
	next.Archived, next.ArchivedAt, next.ArchiveReason = true, next.UpdatedAt, strings.TrimSpace(reason)
	if err := s.saveProductLocked(next); err != nil {
		return Record{}, err
	}
	s.audit(AuditArchived, next, map[string]any{"reason": next.ArchiveReason}, actor)
	return next.clone(), nil
}
