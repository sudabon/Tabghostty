// Tabghostty: add-program-status — tests for program-status「Program status
// records」「Program status record lifetimes」「Program status record limit」
// 「Session program status aggregate」「Program status display text」.
package programstatus

import (
	"fmt"
	"sort"
	"sync"
	"testing"

	"github.com/sudabon/webtabinal/internal/osc"
)

func intp(v int) *int { return &v }

func report(id, state string) osc.ProgramReport {
	return osc.ProgramReport{ID: id, State: state}
}

func ids(s *Store) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.records))
	for id := range s.records {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func mustAggregate(t *testing.T, s *Store) Aggregate {
	t.Helper()
	agg := s.Aggregate()
	if agg == nil {
		t.Fatal("aggregate = nil, want a status")
	}
	return *agg
}

func TestReplacementDropsOmittedKeys(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{State: "working", Progress: intp(40), Msg: "Building", App: "cargo"})
	s.Apply(osc.ProgramReport{State: "working"})

	agg := mustAggregate(t, s)
	if agg.Progress != nil || agg.Message != "" || agg.App != "" {
		t.Fatalf("aggregate = %+v, want progress, message, and app gone", agg)
	}
}

func TestClearRemovesDescendantsOnly(t *testing.T) {
	s := NewStore()
	for _, id := range []string{"a", "a/b", "a/b/c", "a/bc"} {
		s.Apply(report(id, "working"))
	}
	s.Apply(report("a/b", "clear"))

	if got, want := fmt.Sprint(ids(s)), "[a a/bc]"; got != want {
		t.Fatalf("records = %s, want %s", got, want)
	}
}

func TestClearWithoutIDRemovesEverything(t *testing.T) {
	s := NewStore()
	s.Apply(report("", "working"))
	s.Apply(report("a", "done"))
	s.Apply(report("b/c", "error"))
	s.Apply(report("", "clear"))

	if s.Len() != 0 || s.Aggregate() != nil {
		t.Fatalf("records = %v, want none", ids(s))
	}
}

func TestPromptCommandEndAndExitDropUnfinishedRecords(t *testing.T) {
	for name, event := range map[string]func(*Store){
		"prompt":      (*Store).OnPrompt,
		"command end": (*Store).OnCommandEnd,
		"exit":        (*Store).OnExit,
	} {
		t.Run(name, func(t *testing.T) {
			s := NewStore()
			for _, st := range []string{"working", "blocked", "idle", "done", "error"} {
				s.Apply(report(st, st))
			}
			event(s)
			if got, want := fmt.Sprint(ids(s)), "[done error]"; got != want {
				t.Fatalf("records = %s, want %s", got, want)
			}
		})
	}
}

func TestDoneSurvivesThePrompt(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{State: "done", App: "cargo"})
	s.OnCommandEnd()
	s.OnPrompt()

	if agg := mustAggregate(t, s); agg.State != "done" {
		t.Fatalf("aggregate = %+v, want done", agg)
	}
}

func TestNextCommandMarksDoneAndErrorSeen(t *testing.T) {
	s := NewStore()
	s.Apply(report("", "done"))
	s.Apply(report("b", "error"))
	s.Apply(report("c", "working"))
	s.OnCommandStart()

	if s.Len() != 3 {
		t.Fatalf("records = %v, want all three kept", ids(s))
	}
	if agg := mustAggregate(t, s); agg.State != "working" {
		t.Fatalf("aggregate = %+v, want working, with done and error no longer shown", agg)
	}
	s.Apply(report("c", "clear"))
	if agg := s.Aggregate(); agg != nil {
		t.Fatalf("aggregate = %+v, want none once only seen records remain", agg)
	}
}

func TestSeenRecordReplacedShowsAgain(t *testing.T) {
	s := NewStore()
	s.Apply(report("", "done"))
	s.OnCommandStart()
	if agg := s.Aggregate(); agg != nil {
		t.Fatalf("aggregate = %+v, want none after the next command", agg)
	}
	s.Apply(report("", "done"))
	if agg := mustAggregate(t, s); agg.State != "done" {
		t.Fatalf("aggregate = %+v, want the replaced record shown", agg)
	}
}

func TestSeenRecordStillPassesItsApp(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{ID: "deploy", State: "done", App: "terraform"})
	s.OnCommandStart()
	s.Apply(report("deploy/us-east", "working"))

	agg := mustAggregate(t, s)
	if agg.State != "working" || agg.App != "terraform" {
		t.Fatalf("aggregate = %+v, want working with app terraform from the seen parent", agg)
	}
}

func TestSeenRecordsCountTowardTheLimitAndAreEvictedFirst(t *testing.T) {
	s := NewStore()
	s.Apply(report("old", "done"))
	s.OnCommandStart()
	for i := 1; i < MaxRecords; i++ {
		s.Apply(report(fmt.Sprintf("r%d", i), "working"))
	}
	if s.Len() != MaxRecords {
		t.Fatalf("records = %d, want %d", s.Len(), MaxRecords)
	}
	s.Apply(report("new", "working"))
	if s.Len() != MaxRecords {
		t.Fatalf("records = %d, want %d", s.Len(), MaxRecords)
	}
	s.mu.Lock()
	_, hasOld := s.records["old"]
	s.mu.Unlock()
	if hasOld {
		t.Fatal("the seen record updated longest ago survived the overflow")
	}
}

func TestResetRemovesEverything(t *testing.T) {
	s := NewStore()
	s.Apply(report("", "done"))
	s.Apply(report("a", "working"))
	s.Apply(report("b", "error"))
	s.OnCommandStart()
	s.OnReset()
	if s.Len() != 0 {
		t.Fatalf("records = %v, want none after RIS", ids(s))
	}
	s.Apply(report("a", "working"))
	s.Reset()
	if s.Len() != 0 {
		t.Fatalf("records = %v, want none after Reset", ids(s))
	}
}

func TestOverflowRemovesTheRecordUpdatedLongestAgo(t *testing.T) {
	s := NewStore()
	for i := 0; i < MaxRecords; i++ {
		s.Apply(report(fmt.Sprintf("r%d", i), "working"))
	}
	// r0 was created first but is now the newest update.
	s.Apply(report("r0", "blocked"))
	s.Apply(report("new", "working"))

	s.mu.Lock()
	_, hasR0 := s.records["r0"]
	_, hasR1 := s.records["r1"]
	_, hasNew := s.records["new"]
	s.mu.Unlock()
	if s.Len() != MaxRecords || !hasR0 || hasR1 || !hasNew {
		t.Fatalf("len=%d r0=%v r1=%v new=%v, want r1 (updated longest ago) evicted", s.Len(), hasR0, hasR1, hasNew)
	}
}

func TestReplacingAnExistingRecordAtTheLimitEvictsNothing(t *testing.T) {
	s := NewStore()
	for i := 0; i < MaxRecords; i++ {
		s.Apply(report(fmt.Sprintf("r%d", i), "working"))
	}
	s.Apply(report("r5", "done"))
	if s.Len() != MaxRecords {
		t.Fatalf("records = %d, want %d", s.Len(), MaxRecords)
	}
	s.mu.Lock()
	_, hasR0 := s.records["r0"]
	s.mu.Unlock()
	if !hasR0 {
		t.Fatal("replacing a record evicted another one")
	}
}

func TestAggregateRootRecordWins(t *testing.T) {
	s := NewStore()
	s.Apply(report("a", "blocked"))
	s.Apply(report("", "idle"))
	if agg := mustAggregate(t, s); agg.State != "idle" {
		t.Fatalf("aggregate = %+v, want the root's idle", agg)
	}
}

func TestAggregatePriorityWithoutRoot(t *testing.T) {
	order := []string{"idle", "done", "working", "error", "blocked"}
	for i := 1; i < len(order); i++ {
		s := NewStore()
		// Add the higher-priority state first so recency cannot explain it.
		s.Apply(report("high", order[i]))
		for j := 0; j < i; j++ {
			s.Apply(report(fmt.Sprintf("low%d", j), order[j]))
		}
		if agg := mustAggregate(t, s); agg.State != order[i] {
			t.Fatalf("aggregate = %+v, want %s to outrank %v", agg, order[i], order[:i])
		}
	}
}

func TestAggregateMostRecentAmongEquals(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{ID: "a", State: "working", Msg: "A"})
	s.Apply(osc.ProgramReport{ID: "b", State: "working", Msg: "B"})
	if agg := mustAggregate(t, s); agg.Message != "B" {
		t.Fatalf("aggregate = %+v, want message B", agg)
	}
	s.Apply(osc.ProgramReport{ID: "a", State: "working", Msg: "A2"})
	if agg := mustAggregate(t, s); agg.Message != "A2" {
		t.Fatalf("aggregate = %+v, want message A2 after a's update", agg)
	}
}

func TestAggregateInheritsAppFromNearestAncestor(t *testing.T) {
	// Spec scenario: deploy (terraform, working) and deploy/us-east (blocked).
	s := NewStore()
	s.Apply(osc.ProgramReport{ID: "deploy", State: "working", App: "terraform"})
	s.Apply(osc.ProgramReport{ID: "deploy/us-east", State: "blocked"})
	if agg := mustAggregate(t, s); agg.State != "blocked" || agg.App != "terraform" {
		t.Fatalf("aggregate = %+v, want blocked with app terraform", agg)
	}

	// The nearest ancestor wins over the root, and a missing level is skipped.
	s = NewStore()
	s.Apply(osc.ProgramReport{State: "done", App: "root-app"})
	s.Apply(osc.ProgramReport{ID: "deploy", State: "idle", App: "terraform"})
	s.Apply(osc.ProgramReport{ID: "deploy/us-east/az1", State: "blocked"})
	s.OnCommandStart() // the root is seen, so the child is chosen
	if agg := mustAggregate(t, s); agg.State != "blocked" || agg.App != "terraform" {
		t.Fatalf("aggregate = %+v, want blocked with app terraform", agg)
	}

	// With no other ancestor, the root's app is used.
	s = NewStore()
	s.Apply(osc.ProgramReport{State: "done", App: "root-app"})
	s.Apply(osc.ProgramReport{ID: "a/b", State: "blocked"})
	s.OnCommandStart()
	if agg := mustAggregate(t, s); agg.State != "blocked" || agg.App != "root-app" {
		t.Fatalf("aggregate = %+v, want blocked with the root's app", agg)
	}
}

func TestAggregateParentArrivingLaterPassesItsApp(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{ID: "deploy/us-east", State: "blocked"})
	s.Apply(osc.ProgramReport{ID: "deploy", State: "working", App: "terraform"})
	if agg := mustAggregate(t, s); agg.State != "blocked" || agg.App != "terraform" {
		t.Fatalf("aggregate = %+v, want blocked with app terraform", agg)
	}
}

func TestAggregateKindAndProgressByState(t *testing.T) {
	cases := []struct {
		state        string
		wantKind     bool
		wantProgress bool
	}{
		{"blocked", true, true},
		{"working", false, true},
		{"done", false, false},
		{"error", false, false},
		{"idle", false, false},
	}
	for _, tc := range cases {
		s := NewStore()
		s.Apply(osc.ProgramReport{State: tc.state, Kind: "auth", Progress: intp(30)})
		agg := mustAggregate(t, s)
		if (agg.Kind == "auth") != tc.wantKind {
			t.Errorf("%s: kind = %q, want present=%v", tc.state, agg.Kind, tc.wantKind)
		}
		if (agg.Progress != nil) != tc.wantProgress {
			t.Errorf("%s: progress = %v, want present=%v", tc.state, agg.Progress, tc.wantProgress)
		}
	}
}

func TestAggregateEmptyStoreIsNil(t *testing.T) {
	if agg := NewStore().Aggregate(); agg != nil {
		t.Fatalf("aggregate = %+v, want nil", agg)
	}
}

func TestStripInvisibleRemovesEveryListedCharacter(t *testing.T) {
	var invisible []rune
	invisible = append(invisible, 0x061C, 0xFEFF)
	for _, span := range [][2]rune{{0x200B, 0x200F}, {0x202A, 0x202E}, {0x2060, 0x2064}, {0x2066, 0x2069}} {
		for r := span[0]; r <= span[1]; r++ {
			invisible = append(invisible, r)
		}
	}
	for _, r := range invisible {
		if got := StripInvisible("a" + string(r) + "b"); got != "ab" {
			t.Errorf("U+%04X: got %q, want %q", r, got, "ab")
		}
	}
	// Neighbours of the ranges and ordinary text stay.
	for _, r := range []rune{0x061B, 0x200A, 0x2010, 0x2029, 0x202F, 0x2065, 0x206A, 0xFEFE, 'é', '日'} {
		text := "a" + string(r) + "b"
		if got := StripInvisible(text); got != text {
			t.Errorf("U+%04X: got %q, want it kept", r, got)
		}
	}
}

func TestMessageIsStoredWithoutDirectionOverrides(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{State: "done", Msg: "invoice‮fdp.exe", Title: "⁦T⁩"})
	if agg := mustAggregate(t, s); agg.Message != "invoicefdp.exe" {
		t.Fatalf("message = %q, want %q", agg.Message, "invoicefdp.exe")
	}
	s.mu.Lock()
	title := s.records[""].title
	s.mu.Unlock()
	if title != "T" {
		t.Fatalf("title = %q, want %q", title, "T")
	}
}

func TestMessageOfOnlyInvisibleCharactersIsKeptEmpty(t *testing.T) {
	s := NewStore()
	s.Apply(osc.ProgramReport{State: "done", Msg: "​​"})
	if agg := mustAggregate(t, s); agg.State != "done" || agg.Message != "" {
		t.Fatalf("aggregate = %+v, want done with an empty message", agg)
	}
}

func TestAggregateEqual(t *testing.T) {
	a := &Aggregate{State: "working", Progress: intp(10)}
	if !a.Equal(&Aggregate{State: "working", Progress: intp(10)}) {
		t.Fatal("same status compared unequal")
	}
	if a.Equal(&Aggregate{State: "working", Progress: intp(50)}) || a.Equal(&Aggregate{State: "working"}) || a.Equal(nil) {
		t.Fatal("different statuses compared equal")
	}
	var none *Aggregate
	if !none.Equal(nil) {
		t.Fatal("nil != nil")
	}
}

func TestStoreIsSafeForConcurrentUse(t *testing.T) {
	s := NewStore()
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				s.Apply(report(fmt.Sprintf("g%d/%d", g, i%10), "working"))
				_ = s.Aggregate()
				switch i % 4 {
				case 0:
					s.OnPrompt()
				case 1:
					s.OnCommandStart()
				case 2:
					s.Apply(report("", "done"))
				}
			}
		}(g)
	}
	wg.Wait()
}
