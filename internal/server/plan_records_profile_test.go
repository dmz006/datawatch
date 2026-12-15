package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/projprofile"
)

// Source: card B4-80 step 6 and operator answer Q-A11: a profile is changed only by the profile functions.
func TestGeneralRecordRoutesRefuseProfiles(t *testing.T) {
	r := newPlanRecordsRig(t)
	ps := projprofile.NewStore(r.store)
	if _, err := ps.Propose(r.project, projprofile.Profile{DefaultBranch: "trunk-zq1"}, "proposer"); err != nil {
		t.Fatal(err)
	}
	rec, ok := r.store.Profile(r.project)
	if !ok {
		t.Fatal("no profile record")
	}
	for _, coll := range []string{"registry-rows", "findings"} {
		for _, ref := range []string{rec.ID, rec.UID} {
			path := prBase + "/" + coll + "/" + ref
			if got := prCall(t, r.s, http.MethodGet, path, nil); got.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d %s", path, got.Code, got.Body.String())
			}
			if got := prCall(t, r.s, http.MethodPut, path, map[string]any{"state": "approved"}); got.Code != http.StatusNotFound {
				t.Errorf("PUT %s = %d %s", path, got.Code, got.Body.String())
			}
		}
		if got := prCall(t, r.s, http.MethodGet, prBase+"/"+coll+"?kind=project_profile", nil); got.Code != http.StatusBadRequest {
			t.Errorf("%s list of the kind = %d %s", coll, got.Code, got.Body.String())
		}
	}
	for _, path := range []string{"/registry-rows", "/findings", "/search?q=profile", "/browse"} {
		got := prCall(t, r.s, http.MethodGet, prBase+path, nil)
		if got.Code != http.StatusOK {
			t.Errorf("GET %s = %d %s", path, got.Code, got.Body.String())
		}
		if body := got.Body.String(); strings.Contains(body, rec.UID) || strings.Contains(body, "trunk-zq1") {
			t.Errorf("GET %s shows the profile: %s", path, body)
		}
	}
	if got := prCall(t, r.s, http.MethodGet, prBase+"/search?q=profile&kind=project_profile", nil); got.Code != http.StatusBadRequest {
		t.Errorf("search of the kind = %d %s", got.Code, got.Body.String())
	}
	after, err := ps.Get(r.project)
	if err != nil || after.State != projprofile.StateProposed || after.Version != 1 {
		t.Fatalf("the general routes changed the profile: %+v %v", after, err)
	}
}
