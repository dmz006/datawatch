package autonomous

import "testing"

// Source: docs/operations.md, "Autonomous Prompt Injection Protection": the daemon records the authenticated peer name in `owner_peer`.
func TestSetPRDOwnerPeerIsStored(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, Config{Enabled: true}, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd, err := m.CreatePRD("add a page", "/proj", "ollama", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	for _, step := range []struct{ peer, want string }{{"nas-peer", "nas-peer"}, {"", "nas-peer"}} {
		if err := m.SetPRDOwnerPeer(prd.ID, step.peer); err != nil {
			t.Fatalf("SetPRDOwnerPeer(%q): %v", step.peer, err)
		}
		reopened, err := NewStore(dir)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		got, ok := reopened.GetPRD(prd.ID)
		if !ok || got.OwnerPeer != step.want {
			t.Fatalf("after %q: stored record found=%v %+v", step.peer, ok, got)
		}
	}
}

// Source: docs/operations.md, "Autonomous Prompt Injection Protection": if the name cannot be recorded the create is refused.
func TestSetPRDOwnerPeerUnknownID(t *testing.T) {
	m, err := NewManager(t.TempDir(), Config{Enabled: true}, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	for _, peer := range []string{"nas-peer", ""} {
		if err := m.SetPRDOwnerPeer("nope", peer); err == nil {
			t.Fatalf("SetPRDOwnerPeer(nope, %q) = nil, want an error", peer)
		}
	}
}
