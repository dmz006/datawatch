package delivery

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

type rulesStartFake struct {
	enabled    bool
	found      bool
	mark       RulesStartMark
	enabledErr error
	loadErr    error
	saveErr    error
	saves      []RulesStartMark
}

func (f *rulesStartFake) EnabledBefore() (bool, error) { return f.enabled, f.enabledErr }

func (f *rulesStartFake) Load() (RulesStartMark, bool, error) { return f.mark, f.found, f.loadErr }

func (f *rulesStartFake) Save(m RulesStartMark) error {
	f.saves = append(f.saves, m)
	return f.saveErr
}

func rulesStartMark(at time.Time) RulesStartMark {
	return RulesStartMark{
		At:          at,
		Versions:    map[string]string{"a": "v1"},
		GivenAtMark: map[string]string{"a": "g1"},
	}
}

func TestRulesStartLineTurnsNothingOlderIntoARequest(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	markAt := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

	t.Run("first pass over one thousand sessions", func(t *testing.T) {
		fake := &rulesStartFake{}
		sessions := make([]RulesSessionVersion, 0, 1000)
		for i := 0; i < 1000; i++ {
			id := fmt.Sprintf("s%04d", i)
			s := RulesSessionVersion{SessionID: id, Current: "c" + id}
			if i%7 == 0 {
				s.Given = "g" + id
			}
			sessions = append(sessions, s)
		}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result == nil {
			t.Fatal("result is nil, want a map")
		}
		if len(result) != 1000 {
			t.Fatalf("len(result) = %d, want 1000", len(result))
		}
		for _, s := range sessions {
			if got := result[s.SessionID]; got != s.Current {
				t.Fatalf("baseline[%s] = %q, want %q", s.SessionID, got, s.Current)
			}
		}
		if len(fake.saves) != 1 {
			t.Fatalf("Save calls = %d, want exactly 1", len(fake.saves))
		}
		saved := fake.saves[0]
		if !saved.At.Equal(now) {
			t.Fatalf("saved.At = %v, want %v", saved.At, now)
		}
		if got := saved.Versions["s0000"]; got != "cs0000" {
			t.Fatalf("saved.Versions[s0000] = %q, want cs0000", got)
		}
		if got := saved.GivenAtMark["s0000"]; got != "gs0000" {
			t.Fatalf("saved.GivenAtMark[s0000] = %q, want gs0000", got)
		}
		if _, ok := saved.GivenAtMark["s0001"]; ok {
			t.Fatal("saved.GivenAtMark has an entry for a session that had no given, want none")
		}
	})

	t.Run("second pass keeps the marked version while the given is unchanged", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2", Given: "g1"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result == nil {
			t.Fatal("result is nil, want a map")
		}
		if got := result["a"]; got != "v1" {
			t.Fatalf("baseline[a] = %q, want v1", got)
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("second pass uses a different given as the baseline", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2", Given: "g2"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result == nil {
			t.Fatal("result is nil, want a map")
		}
		if got := result["a"]; got != "g2" {
			t.Fatalf("baseline[a] = %q, want g2", got)
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("new session without a given gets an empty baseline", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "n", Started: markAt.Add(time.Minute), Current: "v3"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result == nil {
			t.Fatal("result is nil, want a map")
		}
		if got, ok := result["n"]; !ok || got != "" {
			t.Fatalf("baseline[n] = %q present=%v, want \"\"", got, ok)
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("new session with a given gets that given", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "n", Started: markAt.Add(time.Minute), Current: "v3", Given: "vx"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result == nil {
			t.Fatal("result is nil, want a map")
		}
		if got := result["n"]; got != "vx" {
			t.Fatalf("baseline[n] = %q, want vx", got)
		}
	})

	t.Run("late capture saves once and later passes keep it", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{
			{SessionID: "a", Current: "v1", Given: "g1"},
			{SessionID: "late", Current: ""},
		}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result == nil {
			t.Fatal("result is nil, want a map")
		}
		if _, ok := result["late"]; ok {
			t.Fatal("result has late, want it left out while it cannot be told")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}

		fake2 := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions2 := []RulesSessionVersion{
			{SessionID: "a", Current: "v2", Given: "g1"},
			{SessionID: "late", Current: "v5"},
		}
		result2, err := RulesBaselines(fake2, sessions2, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result2 == nil {
			t.Fatal("result is nil, want a map")
		}
		if got := result2["late"]; got != "v5" {
			t.Fatalf("baseline[late] = %q, want v5", got)
		}
		if got := result2["a"]; got != "v1" {
			t.Fatalf("baseline[a] = %q, want v1", got)
		}
		if len(fake2.saves) != 1 {
			t.Fatalf("Save calls = %d, want exactly 1", len(fake2.saves))
		}
		saved := fake2.saves[0]
		if got := saved.Versions["late"]; got != "v5" {
			t.Fatalf("saved.Versions[late] = %q, want v5", got)
		}
		if got := saved.Versions["a"]; got != "v1" {
			t.Fatalf("saved.Versions[a] = %q, want v1", got)
		}
		if _, ok := fake2.mark.Versions["late"]; ok {
			t.Fatal("the loaded mark was changed, want only copies changed")
		}

		fake3 := &rulesStartFake{enabled: true, found: true, mark: saved}
		sessions3 := []RulesSessionVersion{
			{SessionID: "a", Current: "v3", Given: "g1"},
			{SessionID: "late", Current: "v6"},
		}
		result3, err := RulesBaselines(fake3, sessions3, now)
		if err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if result3 == nil {
			t.Fatal("result is nil, want a map")
		}
		if got := result3["late"]; got != "v5" {
			t.Fatalf("baseline[late] = %q, want the captured v5", got)
		}
		if got := result3["a"]; got != "v1" {
			t.Fatalf("baseline[a] = %q, want v1", got)
		}
		if len(fake3.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake3.saves))
		}
	})

	t.Run("not found while enabled refuses without saving", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: false}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, ErrNoRulesStartMark) {
			t.Fatalf("err = %v, want errors.Is ErrNoRulesStartMark", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("enabled before error refuses without saving", func(t *testing.T) {
		fake := &rulesStartFake{enabledErr: errors.New("the enabled check failed")}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, ErrNoRulesStartMark) {
			t.Fatalf("err = %v, want errors.Is ErrNoRulesStartMark", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("load error refuses without saving", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, loadErr: errors.New("the load failed")}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, ErrNoRulesStartMark) {
			t.Fatalf("err = %v, want errors.Is ErrNoRulesStartMark", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("save failure on the first pass changes nothing", func(t *testing.T) {
		saveErr := errors.New("the save failed")
		fake := &rulesStartFake{saveErr: saveErr}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v1"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, saveErr) {
			t.Fatalf("err = %v, want the save error", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
	})

	t.Run("save failure on a late capture changes nothing", func(t *testing.T) {
		saveErr := errors.New("the save failed")
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt), saveErr: saveErr}
		sessions := []RulesSessionVersion{{SessionID: "late", Current: "v5"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, saveErr) {
			t.Fatalf("err = %v, want the save error", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
	})

	t.Run("first pass leaves out a session that cannot be told", func(t *testing.T) {
		fake := &rulesStartFake{}
		sessions := []RulesSessionVersion{{SessionID: "x", Current: ""}, {SessionID: "y", Current: "v1", Given: "g"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil || result == nil {
			t.Fatalf("got %v %v, want a map and nil", result, err)
		}
		if _, ok := result["x"]; ok {
			t.Fatal("result has x, want it left out")
		}
		if len(fake.saves) != 1 {
			t.Fatalf("Save calls = %d, want 1", len(fake.saves))
		}
		if _, ok := fake.saves[0].Versions["x"]; ok {
			t.Fatal("the mark has x, want it left out")
		}
	})

	t.Run("marked session with no given keeps the marked version", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		result, err := RulesBaselines(fake, []RulesSessionVersion{{SessionID: "a", Current: "v2"}}, now)
		if err != nil || result == nil {
			t.Fatalf("got %v %v, want a map and nil", result, err)
		}
		if got := result["a"]; got != "v1" {
			t.Fatalf("baseline[a] = %q, want v1", got)
		}
	})

	t.Run("a session started exactly at the mark counts as running at it", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "m", Started: markAt, Current: "v7", Given: "vx"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil || result == nil {
			t.Fatalf("got %v %v, want a map and nil", result, err)
		}
		if got := result["m"]; got != "v7" {
			t.Fatalf("baseline[m] = %q, want v7", got)
		}
		if len(fake.saves) != 1 || fake.saves[0].Versions["m"] != "v7" {
			t.Fatalf("saves = %+v, want one save with m at v7", fake.saves)
		}
	})

	t.Run("late capture without a given records no given at the mark", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		if _, err := RulesBaselines(fake, []RulesSessionVersion{{SessionID: "late", Current: "v5"}}, now); err != nil {
			t.Fatalf("RulesBaselines error = %v, want nil", err)
		}
		if len(fake.saves) != 1 {
			t.Fatalf("Save calls = %d, want 1", len(fake.saves))
		}
		if _, ok := fake.saves[0].GivenAtMark["late"]; ok {
			t.Fatal("GivenAtMark has late, want no entry")
		}
	})

	t.Run("an empty session id is an error and nothing is saved", func(t *testing.T) {
		fake := &rulesStartFake{}
		sessions := []RulesSessionVersion{{SessionID: "", Current: "v1"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err == nil {
			t.Fatal("RulesBaselines succeeded, want an error for an empty session id")
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("first pass with no sessions still saves the mark", func(t *testing.T) {
		fake := &rulesStartFake{}
		result, err := RulesBaselines(fake, nil, now)
		if err != nil || result == nil || len(result) != 0 {
			t.Fatalf("got %v %v, want an empty map and nil", result, err)
		}
		if len(fake.saves) != 1 {
			t.Fatalf("Save calls = %d, want 1", len(fake.saves))
		}
	})

	t.Run("a found mark with EnabledBefore false refuses without saving", func(t *testing.T) {
		fake := &rulesStartFake{enabled: false, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, ErrNoRulesStartMark) {
			t.Fatalf("err = %v, want errors.Is ErrNoRulesStartMark", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("load error with EnabledBefore false refuses without saving", func(t *testing.T) {
		fake := &rulesStartFake{enabled: false, loadErr: errors.New("the mark file is damaged")}
		sessions := []RulesSessionVersion{{SessionID: "a", Current: "v2"}}
		result, err := RulesBaselines(fake, sessions, now)
		if !errors.Is(err, ErrNoRulesStartMark) {
			t.Fatalf("err = %v, want errors.Is ErrNoRulesStartMark", err)
		}
		if result != nil {
			t.Fatal("result is not nil, want nil")
		}
		if len(fake.saves) != 0 {
			t.Fatalf("Save calls = %d, want 0", len(fake.saves))
		}
	})

	t.Run("late capture keeps the given it had at the mark", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: rulesStartMark(markAt)}
		sessions := []RulesSessionVersion{{SessionID: "late", Current: "v5", Given: "gl"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil || result == nil {
			t.Fatalf("got %v %v, want a map and nil", result, err)
		}
		if got := result["late"]; got != "v5" {
			t.Fatalf("baseline[late] = %q, want v5", got)
		}
		if len(fake.saves) != 1 {
			t.Fatalf("Save calls = %d, want 1", len(fake.saves))
		}
		saved := fake.saves[0]
		if got := saved.GivenAtMark["late"]; got != "gl" {
			t.Fatalf("saved.GivenAtMark[late] = %q, want gl", got)
		}
		if got := saved.GivenAtMark["a"]; got != "g1" {
			t.Fatalf("saved.GivenAtMark[a] = %q, want g1", got)
		}
		if _, ok := fake.mark.GivenAtMark["late"]; ok {
			t.Fatal("the loaded GivenAtMark was changed, want only a copy changed")
		}
	})

	t.Run("nil loaded maps take a late capture without panicking", func(t *testing.T) {
		fake := &rulesStartFake{enabled: true, found: true, mark: RulesStartMark{At: markAt}}
		sessions := []RulesSessionVersion{{SessionID: "late", Current: "v5", Given: "gl"}}
		result, err := RulesBaselines(fake, sessions, now)
		if err != nil || result == nil {
			t.Fatalf("got %v %v, want a map and nil", result, err)
		}
		if got := result["late"]; got != "v5" {
			t.Fatalf("baseline[late] = %q, want v5", got)
		}
		if len(fake.saves) != 1 {
			t.Fatalf("Save calls = %d, want 1", len(fake.saves))
		}
		saved := fake.saves[0]
		if saved.Versions["late"] != "v5" || saved.GivenAtMark["late"] != "gl" {
			t.Fatalf("saved = %+v, want late at v5 with given gl", saved)
		}
	})
}
