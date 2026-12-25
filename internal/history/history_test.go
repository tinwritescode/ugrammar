package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInsightsCountRepeatsHideSinglesAndPersist(t *testing.T) {
	dir := t.TempDir()
	s := OpenInsights(dir)
	s.Record("I has a cat", "I have a cat", []string{"has → have: subject-verb agreement"})
	if got := s.Top(10); got == nil || len(got) != 0 {
		t.Fatalf("a single fix is not an insight: %v", got)
	}
	s.Record("She has two dogs", "She has two dogs", nil)
	s.Record("We has fun", "We have fun", nil)
	got := OpenInsights(dir).Top(10)
	if len(got) != 1 || got[0] != (Insight{"has", "have", 2, "has → have: subject-verb agreement"}) {
		t.Fatalf("%+v", got)
	}
}

func TestInsightsReadAndWriteTheExistingFormat(t *testing.T) {
	file := filepath.Join(t.TempDir(), "insights.json")
	os.WriteFile(file, []byte(`{"has→have":{"from":"has","to":"have","count":3,"note":"has → have: x"},"a→an":{"from":"a","to":"an","count":1}}`), 0o644)
	s := OpenInsights(filepath.Dir(file))
	s.Record("a apple", "an apple", nil)
	if b, _ := os.ReadFile(file); string(b) != `{"has→have":{"from":"has","to":"have","count":3,"note":"has → have: x"},"a→an":{"from":"a","to":"an","count":2}}` {
		t.Errorf("%s", b)
	}
	s.Clear()
	if b, _ := os.ReadFile(file); string(b) != "{}" {
		t.Errorf("%s", b)
	}
}

func TestInsightsSkipLongPairs(t *testing.T) {
	s := OpenInsights(t.TempDir())
	ok, long := strings.Repeat("😀", 20), strings.Repeat("😀", 21) // 40 and 42 UTF-16 units
	for range 2 {
		s.Record("x "+ok+" y", "x z y", nil)
		s.Record("x "+long+" y", "x w y", nil)
	}
	if got := s.Top(10); len(got) != 1 || got[0].From != ok {
		t.Errorf("%+v", got)
	}
}

func TestInsightsEvictTheLowestCounts(t *testing.T) {
	s := OpenInsights(t.TempDir())
	s.Record("keep", "kept", nil)
	s.Record("keep", "kept", nil)
	for i := range maxInsights {
		s.Record(fmt.Sprintf("w%d", i), fmt.Sprintf("v%d", i), nil)
	}
	if len(s.entries) != maxInsights || s.entries[0].From != "keep" || s.entries[1].key != "w1→v1" {
		t.Errorf("%d entries, first %+v", len(s.entries), s.entries[:2])
	}
}

const monday = 20766 // 2026-11-09

func TestStatsByWeek(t *testing.T) {
	dir := t.TempDir()
	s := OpenStats(dir)
	s.Record(monday-3, 10, 1)
	s.Record(monday, 20, 2)
	s.Record(monday+6, 5, 0)
	want := WeekSummary{This: Week{25, 2}, Last: Week{10, 1}}
	if got := s.Summary(monday + 2); got != want {
		t.Errorf("%+v", got)
	}
	if got := OpenStats(dir).Summary(monday + 2); got != want {
		t.Errorf("reloaded: %+v", got)
	}
	if got := s.Summary(monday + 14); got != (WeekSummary{}) {
		t.Errorf("two weeks later: %+v", got)
	}
}

func TestStatsKeepEightWeeks(t *testing.T) {
	s := OpenStats(t.TempDir())
	for i := range 10 {
		s.Record(monday+i*7, 1, 0)
	}
	if len(s.weeks) != keepWeeks || s.Summary(monday+9*7).Last != (Week{1, 0}) {
		t.Errorf("%v", s.weeks)
	}
}
