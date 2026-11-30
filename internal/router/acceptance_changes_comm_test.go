package router

import "testing"

func TestAcceptanceComm_ReviewingTheChangesCarriesTheHash(t *testing.T) {
	path, body, ok := acceptanceCommRequest("confirm", "R1 changes yes abc123 I reviewed them")
	if !ok || path != "/api/acceptance/confirm" || body["item"] != "changes" || body["answer"] != "yes" || body["hash"] != "abc123" || body["words"] != "I reviewed them" {
		t.Fatalf("%v %v %v", path, body, ok)
	}
	if _, _, ok := acceptanceCommRequest("confirm", "R1 changes yes abc123"); ok {
		t.Fatal("an answer with no words")
	}
}
