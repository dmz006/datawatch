package autonomous

import "testing"

// Source: docs/howto/automata-planning-failures.md "A reply that is not valid JSON takes the same retry"
func TestDecomposeBrokenReplyShapesRetryWithGuidance(t *testing.T) {
	rows := []struct {
		name  string
		reply string
	}{
		{"emptyTitle", `{"title":"","stories":[{"title":"S","tasks":[{"title":"","spec":"do it"}]}]}`},
		{"badEscape", `{"title":"T","stories":[{"title":"S","tasks":[{"title":"Task","spec":"run \q now"}]}]}`},
		{"oneTaskObject", `{"title":"T","stories":[{"title":"S","tasks":{"title":"Task","spec":"do it"}}]}`},
		{"truncated", validPlanJSON[:len(validPlanJSON)-18]},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.AutoFixRetries = 1
			var specs []string
			m, err := NewManager(t.TempDir(), cfg, func(req DecomposeRequest) (string, error) {
				specs = append(specs, req.Spec)
				if len(specs) == 1 {
					return row.reply, nil
				}
				return validPlanJSON, nil
			})
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			prd, err := m.CreatePRD("spec", "/p", "", "", "")
			if err != nil {
				t.Fatalf("CreatePRD: %v", err)
			}

			_, derr := m.Decompose(prd.ID)

			final, ok := m.Store().GetPRD(prd.ID)
			if !ok {
				t.Fatal("Automaton record is gone")
			}
			if final.Status != PRDNeedsReview {
				t.Fatalf("status = %s after %d call(s), want %s; err=%v failure=%+v",
					final.Status, len(specs), PRDNeedsReview, derr, final.LastDecomposeFailure)
			}
			if final.LastDecomposeFailure != nil {
				t.Errorf("LastDecomposeFailure = %+v, want nil", final.LastDecomposeFailure)
			}
			stories := m.store.storiesSnapshot(prd.ID)
			if len(stories) == 0 || len(stories[0].Tasks) == 0 {
				t.Fatalf("stored stories = %+v, want at least one story with a task", stories)
			}
			switch len(specs) {
			case 1:
			case 2:
				if !contains(specs[1], "Your previous attempt failed") {
					t.Errorf("second prompt carries no parse-error guidance: %q", specs[1])
				}
				if got := final.RetryCountsByCategory["content"]; got != 1 {
					t.Errorf("content retries = %d, want 1", got)
				}
				if got := final.RetryCountsByCategory["infra"]; got != 0 {
					t.Errorf("infra retries = %d, want 0", got)
				}
			default:
				t.Errorf("planner called %d times, want 1 or 2", len(specs))
			}
		})
	}
}
