package inference

import (
	"testing"
	"time"
)

// TestBudgetWindowKindsAcrossDaylightSaving: a weekly budget window keeps its local clock
// time through both clock changes, and a rolling one stays its length in real hours.
func TestBudgetWindowKindsAcrossDaylightSaving(t *testing.T) {
	weekly := BudgetWindow{CeilingUSD: 1, Weekday: "sunday", Time: "07:00", Zone: "America/New_York"}
	rolling := BudgetWindow{CeilingUSD: 1, Hours: 24, Zone: "America/New_York"}
	for _, c := range []struct {
		name, now, start, end string
		hours                 float64
	}{
		{"clocks back", "2026-10-28T12:00:00-04:00", "2026-10-25T07:00:00-04:00", "2026-11-01T07:00:00-05:00", 169},
		{"clocks forward", "2027-03-10T12:00:00-05:00", "2027-03-07T07:00:00-05:00", "2027-03-14T07:00:00-04:00", 167},
	} {
		at := func(s string) time.Time {
			v, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		start, end := weekly.WindowAt(at(c.now))
		if !start.Equal(at(c.start)) || !end.Equal(at(c.end)) || end.Sub(start).Hours() != c.hours {
			t.Errorf("%s weekly: %v to %v", c.name, start, end)
		}
		after := at(c.end).Add(time.Hour)
		if s, e := rolling.WindowAt(after); !e.Equal(after) || e.Sub(s) != 24*time.Hour {
			t.Errorf("%s rolling: %v to %v", c.name, s, e)
		}
	}
}
