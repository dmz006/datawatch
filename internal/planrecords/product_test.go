package planrecords

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func text(v string) *string               { return &v }
func names(v ...string) *[]string         { return &v }
func relations(v ...Relation) *[]Relation { return &v }
func linkConflict(err error) *ErrLinkConflict {
	var e *ErrLinkConflict
	errors.As(err, &e)
	return e
}

func mustProduct(t *testing.T, s *Store, p ProductPatch) Record {
	t.Helper()
	out, err := s.CreateProduct(p)
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	return out
}

func reopen(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if skipped := s.Skipped(); len(skipped) != 0 {
		t.Fatalf("files skipped at open: %v", skipped)
	}
	return s
}

// Source: design "the product record": id, title, goal, projects, roadmap release plan, archived; no status.
func TestProductRecordLoadsAfterRestart(t *testing.T) {
	s, dir, _, _ := newTestStore(t, nil)
	ordinary := mustCreate(t, s, Record{Kind: KindPlan, Project: "datawatch", Title: "Some plan"})
	release := mustCreate(t, s, Record{Kind: KindPlan, Project: "datawatch", Title: "Release 10.0", PlanKind: PlanKindRelease, Release: "10.0"})

	if _, err := s.CreateProduct(ProductPatch{Title: text("datawatch"), RoadmapPlan: text(ordinary.ID)}); !isInvalid(err) {
		t.Fatalf("a roadmap plan that is not a release plan must be refused, got %v", err)
	}
	made := mustProduct(t, s, ProductPatch{
		Title: text("datawatch"), Goal: text("One product"), Projects: names("datawatch", "datawatch-app"),
		RoadmapPlan: text(release.ID),
		Relations:   relations(Relation{FromProject: "datawatch-app", ToProject: "datawatch", Kind: RelationParity, Note: "same screens"}),
	})
	if made.UID == "" || made.ID != "datawatch" || made.CreatedAt == "" || made.UpdatedAt == "" {
		t.Fatalf("identity and times not set: %+v", made)
	}
	if made.RoadmapPlan != release.UID || made.State != "" || made.Project != "" {
		t.Fatalf("want the plan's uid, no state and no project: %+v", made)
	}

	again := reopen(t, dir)
	for _, ref := range []string{made.ID, made.UID, "DataWatch"} {
		got, err := again.GetProduct(ref)
		if err != nil || !reflect.DeepEqual(got, made) {
			t.Fatalf("get %q after restart: %v\n got %+v\nwant %+v", ref, err, got, made)
		}
	}
	if list := again.ListProducts(ArchiveScope{}); len(list) != 1 || list[0].UID != made.UID {
		t.Fatalf("list after restart: %+v", list)
	}

	if _, err := again.ArchiveProduct(made.ID, "replaced", "operator"); err != nil {
		t.Fatal(err)
	}
	third := reopen(t, dir)
	if list := third.ListProducts(ArchiveScope{}); len(list) != 0 {
		t.Fatalf("an archived product is in the default list: %+v", list)
	}
	list := third.ListProducts(ArchiveScope{IncludeArchived: true})
	if len(list) != 1 || !list[0].Archived || list[0].ArchivedAt == "" || list[0].ArchiveReason != "replaced" {
		t.Fatalf("archive mark not kept: %+v", list)
	}
}

// Source: operator decision 2026-12-06: one product per project.
func TestProjectBelongsToAtMostOneProduct(t *testing.T) {
	s, dir, _, _ := newTestStore(t, nil)
	first := mustProduct(t, s, ProductPatch{Title: text("First"), Projects: names("datawatch", "datawatch-app")})

	_, err := s.CreateProduct(ProductPatch{Title: text("Second"), Projects: names("other", "datawatch-app")})
	if c := linkConflict(err); c == nil || c.Kind != "project" || c.ID != "datawatch-app" || c.Holder != first.ID {
		t.Fatalf("create with a held project: %v", err)
	}
	second := mustProduct(t, s, ProductPatch{Title: text("Second"), Projects: names("other")})
	if _, err := s.UpdateProduct(second.ID, ProductPatch{Projects: names("other", "datawatch")}); linkConflict(err) == nil {
		t.Fatalf("update adding a held project: %v", err)
	}
	if got, _ := s.GetProduct(second.ID); !reflect.DeepEqual(got.Projects, []string{"other"}) {
		t.Fatalf("a refused update changed the product: %v", got.Projects)
	}
	var taken *ErrTitleConflict
	if _, err := s.CreateProduct(ProductPatch{Title: text("first")}); !errors.As(err, &taken) {
		t.Fatalf("a second product of the same name: %v", err)
	}

	if _, err := s.Create(Record{Kind: KindProduct, Title: "Third", Projects: []string{"datawatch"}}); !isInvalid(err) {
		t.Fatalf("general create of a product: %v", err)
	}
	if _, err := s.Create(Record{Kind: KindPlan, Project: "datawatch", Title: "P", Projects: []string{"datawatch"}}); !isInvalid(err) {
		t.Fatalf("product fields on a plan: %v", err)
	}
	if _, err := s.Update(first.ID, Patch{Goal: text("changed")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("general update of a product: %v", err)
	}
	if recs, total := s.List(Filter{}); total != 0 {
		t.Fatalf("general list shows products: %+v", recs)
	}

	if _, err := s.ArchiveProduct(first.ID, "", "operator"); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, dir)
	if _, err := s.UpdateProduct(second.ID, ProductPatch{Projects: names("other", "datawatch")}); linkConflict(err) == nil {
		t.Fatalf("an archived product still holds its projects: %v", err)
	}
	if _, err := s.UpdateProduct(first.ID, ProductPatch{Projects: names("datawatch-app")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProduct(second.ID, ProductPatch{Projects: names("other", "datawatch")}); err != nil {
		t.Fatalf("a removed project is free again: %v", err)
	}
}

// Source: operator decision 2026-12-06: relations are data only, between projects of the product.
func TestRelationNamesTwoProjectsOfTheProduct(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	p := mustProduct(t, s, ProductPatch{Title: text("datawatch"), Projects: names("datawatch", "datawatch-app", "datawatch-hacs")})

	for name, bad := range map[string]Relation{
		"from outside": {FromProject: "other", ToProject: "datawatch", Kind: RelationParity},
		"to outside":   {FromProject: "datawatch", ToProject: "other", Kind: RelationParity},
		"one missing":  {FromProject: "datawatch", Kind: RelationParity},
		"same project": {FromProject: "datawatch", ToProject: "datawatch", Kind: RelationParity},
		"unknown kind": {FromProject: "datawatch", ToProject: "datawatch-app", Kind: "blocks"},
	} {
		if _, err := s.UpdateProduct(p.ID, ProductPatch{Relations: relations(bad)}); !isInvalid(err) {
			t.Errorf("%s: want refusal, got %v", name, err)
		}
	}

	all := []Relation{
		{FromProject: "datawatch-app", ToProject: "datawatch", Kind: RelationParity},
		{FromProject: "datawatch-hacs", ToProject: "datawatch", Kind: RelationIntegration},
		{FromProject: "datawatch-hacs", ToProject: "datawatch-app", Kind: RelationDependsOn},
	}
	got, err := s.UpdateProduct(p.ID, ProductPatch{Relations: &all})
	if err != nil || !reflect.DeepEqual(got.Relations, all) {
		t.Fatalf("the three kinds: %v %+v", err, got.Relations)
	}
	got.Relations[0].Note = "caller edit"
	if again, _ := s.GetProduct(p.ID); again.Relations[0].Note != "" {
		t.Fatal("a caller can alter the stored product through the returned record")
	}

	if _, err := s.UpdateProduct(p.ID, ProductPatch{Projects: names("datawatch", "datawatch-app")}); !isInvalid(err) {
		t.Fatalf("removing a project a relation names: %v", err)
	}
	if _, err := s.UpdateProduct(p.ID, ProductPatch{Projects: names("datawatch", "datawatch-app"), Relations: relations(all[0])}); err != nil {
		t.Fatalf("removing the project together with its relations: %v", err)
	}
}

// Source: design "the product record": the title, goal, projects, relations and note have limits.
func TestProductFieldLimitsAreRefused(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	long := func(n int) string { return strings.Repeat("a", n) }
	for name, p := range map[string]ProductPatch{
		"empty title":       {Title: text("  ")},
		"long title":        {Title: text(long(MaxTitleRunes + 1))},
		"long goal":         {Title: text("P"), Goal: text(long(MaxGoalRunes + 1))},
		"malformed project": {Title: text("P"), Projects: names("Bad Name!")},
		"duplicate project": {Title: text("P"), Projects: names("datawatch", "datawatch")},
	} {
		if _, err := s.CreateProduct(p); !isInvalid(err) {
			t.Errorf("%s: want refusal, got %v", name, err)
		}
	}

	projects := names("datawatch", "datawatch-app")
	tooMany := make([]Relation, MaxLinks+1)
	for i := range tooMany {
		tooMany[i] = Relation{FromProject: "datawatch", ToProject: "datawatch-app", Kind: RelationParity}
	}
	base := ProductPatch{Title: text("P"), Projects: projects}
	for name, rels := range map[string][]Relation{
		"too many relations": tooMany,
		"long relation note": {{FromProject: "datawatch", ToProject: "datawatch-app", Kind: RelationParity, Note: long(MaxReasonRunes + 1)}},
	} {
		p := base
		p.Relations = &rels
		if _, err := s.CreateProduct(p); !isInvalid(err) {
			t.Errorf("%s: want refusal, got %v", name, err)
		}
	}

	// A product with a project or a state set is refused by the record check itself.
	for name, r := range map[string]Record{
		"project set": {Kind: KindProduct, ID: "p", Title: "P", Project: "datawatch"},
		"state set":   {Kind: KindProduct, ID: "p", Title: "P", State: "open"},
	} {
		if err := r.validateProduct(); !isInvalid(err) {
			t.Errorf("%s: want refusal, got %v", name, err)
		}
	}
	if list := s.ListProducts(ArchiveScope{}); len(list) != 0 {
		t.Fatalf("a refused create stored a product: %+v", list)
	}
}

// Source: design "the product record": an update of an unknown product or with no change does nothing.
func TestUpdateProductRefusesAnUnknownRefAndKeepsAnUnchangedOne(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	p := mustProduct(t, s, ProductPatch{Title: text("datawatch"), Projects: names("datawatch")})
	if _, err := s.UpdateProduct("no-such-product", ProductPatch{Goal: text("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown ref: want ErrNotFound, got %v", err)
	}
	got, err := s.UpdateProduct(p.ID, ProductPatch{})
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("no-change update: %v\n got %+v\nwant %+v", err, got, p)
	}
}

// Source: design "the product record": archiving is done once; a second archive keeps the first mark.
func TestArchiveProductTwiceKeepsTheFirstMark(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	p := mustProduct(t, s, ProductPatch{Title: text("datawatch")})
	first, err := s.ArchiveProduct(p.ID, "first", "operator")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ArchiveProduct(p.ID, "second", "operator")
	if err != nil || second.ArchiveReason != "first" || second.ArchivedAt != first.ArchivedAt {
		t.Fatalf("second archive: %v %+v (first %+v)", err, second, first)
	}
}

// Source: design "the product record": ListProducts returns every product of the store.
func TestListProductsReturnsEveryProduct(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	a := mustProduct(t, s, ProductPatch{Title: text("alpha"), Projects: names("alpha")})
	b := mustProduct(t, s, ProductPatch{Title: text("beta"), Projects: names("beta")})
	list := s.ListProducts(ArchiveScope{})
	seen := map[string]bool{}
	for _, r := range list {
		seen[r.UID] = true
	}
	if len(list) != 2 || !seen[a.UID] || !seen[b.UID] {
		t.Fatalf("want both products, got %+v", list)
	}
}

// Source: design "the product's current roadmap and release plan" (B4-05): an archived or unknown plan is not a roadmap.
func TestRoadmapPlanMustBeCurrentAndKnown(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	release := mustCreate(t, s, Record{Kind: KindPlan, Project: "datawatch", Title: "Release 10.0", PlanKind: PlanKindRelease, Release: "10.0"})
	if _, err := s.Archive(release.ID, "old", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProduct(ProductPatch{Title: text("datawatch"), RoadmapPlan: text(release.ID)}); !isInvalid(err) {
		t.Fatalf("an archived release plan as roadmap: want refusal, got %v", err)
	}
	_, err := s.CreateProduct(ProductPatch{Title: text("datawatch"), RoadmapPlan: text("no-such-plan")})
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "no-such-plan") {
		t.Fatalf("unknown roadmap plan: want ErrNotFound naming it, got %v", err)
	}
}

// Source: operator ruling 2026-12-11 (Q-A10: an archived plan keeps its links): an archived product keeps its projects.
func TestAnArchivedProductKeepsItsProjects(t *testing.T) {
	s, _, _, _ := newTestStore(t, nil)
	first := mustProduct(t, s, ProductPatch{Title: text("First"), Projects: names("datawatch")})
	if _, err := s.ArchiveProduct(first.ID, "replaced", "operator"); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateProduct(ProductPatch{Title: text("Second"), Projects: names("datawatch")})
	if c := linkConflict(err); c == nil || c.Holder != first.ID {
		t.Fatalf("a project of an archived product must stay held, got %v", err)
	}
}

// Source: design "the product record": a product file that is not where its kind and uid say it belongs is left out when the store opens.
func TestAMisplacedOrBrokenProductFileIsSkippedAtOpen(t *testing.T) {
	s, dir, _, _ := newTestStore(t, nil)
	made := mustProduct(t, s, ProductPatch{Title: text("datawatch")})
	valid, err := os.ReadFile(s.path(KindProduct, made.UID))
	if err != nil {
		t.Fatal(err)
	}
	// The wrong-kind record is a valid plan, so only the kind check can leave it out.
	var plan Record
	if err := json.Unmarshal(valid, &plan); err != nil {
		t.Fatal(err)
	}
	plan.Kind, plan.UID, plan.Project, plan.State = KindPlan, "wrong-kind", "datawatch", StateOpen
	wrongKind, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}

	bad := []string{s.path(KindProduct, plan.UID), s.path(KindProduct, "wrong-uid"), s.path(KindProduct, "not-json")}
	notes := filepath.Join(filepath.Dir(bad[0]), "notes.txt")
	for p, body := range map[string][]byte{bad[0]: wrongKind, bad[1]: valid, bad[2]: []byte("not json"), notes: []byte("not json")} {
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	again, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if list := again.ListProducts(ArchiveScope{}); len(list) != 1 || list[0].UID != made.UID {
		t.Fatalf("want only the valid product, got %+v", list)
	}
	skipped := again.Skipped()
	sort.Strings(skipped)
	sort.Strings(bad)
	if !reflect.DeepEqual(skipped, bad) {
		t.Fatalf("skipped files:\n got %v\nwant %v", skipped, bad)
	}
}
