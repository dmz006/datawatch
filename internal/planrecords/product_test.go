package planrecords

import (
	"errors"
	"reflect"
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
