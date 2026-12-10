// Tabghostty: tests for the recently closed list (openspec/changes/add-undo-close-tab
// design D5, spec undo-close-tab "Recently closed list").
package session

import (
	"fmt"
	"testing"
	"time"
)

func closedIDs(entries []closedEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

func TestClosedListNewestFirst(t *testing.T) {
	var l closedList
	base := time.Now()
	// Added out of close order: a hidden session closed earlier can reach the
	// list after a tab closed later without a grace period.
	l.add(closedEntry{ID: "b", seq: 2, ClosedAt: base.Add(2 * time.Second)})
	l.add(closedEntry{ID: "a", seq: 1, ClosedAt: base.Add(time.Second)})
	l.add(closedEntry{ID: "c", seq: 3, ClosedAt: base.Add(3 * time.Second)})

	if got, want := fmt.Sprint(closedIDs(l.list())), "[c b a]"; got != want {
		t.Fatalf("list = %s, want %s", got, want)
	}
	if e, ok := l.newest(); !ok || e.ID != "c" {
		t.Fatalf("newest = %+v, %v; want c", e, ok)
	}
}

func TestClosedListDropsOldestOnEleventh(t *testing.T) {
	var l closedList
	for i := 1; i <= 11; i++ {
		l.add(closedEntry{ID: fmt.Sprintf("s%d", i), seq: uint64(i)})
	}
	got := l.list()
	if len(got) != maxClosedEntries {
		t.Fatalf("len = %d, want %d", len(got), maxClosedEntries)
	}
	if got[0].ID != "s11" || got[len(got)-1].ID != "s2" {
		t.Fatalf("list = %v, want s11 … s2 (s1 dropped)", closedIDs(got))
	}

	// An entry closed before everything kept is the one dropped at once.
	l.add(closedEntry{ID: "old", seq: 0})
	if got := closedIDs(l.list()); len(got) != maxClosedEntries || got[len(got)-1] != "s2" {
		t.Fatalf("list after adding an older entry = %v, want it dropped", got)
	}
}

func TestClosedListTakeRemoves(t *testing.T) {
	var l closedList
	l.add(closedEntry{ID: "a", seq: 1, Cwd: "/a"})
	l.add(closedEntry{ID: "b", seq: 2, Cwd: "/b"})

	e, ok := l.take("a")
	if !ok || e.Cwd != "/a" {
		t.Fatalf("take(a) = %+v, %v", e, ok)
	}
	if got := fmt.Sprint(closedIDs(l.list())); got != "[b]" {
		t.Fatalf("list after take = %s, want [b]", got)
	}
	if _, ok := l.take("a"); ok {
		t.Fatal("take(a) succeeded twice")
	}
	l.clear()
	if _, ok := l.newest(); ok {
		t.Fatal("newest after clear found an entry")
	}
}

func TestClosedListListIsACopy(t *testing.T) {
	var l closedList
	l.add(closedEntry{ID: "a", seq: 1})
	got := l.list()
	got[0].ID = "changed"
	if e, _ := l.newest(); e.ID != "a" {
		t.Fatalf("changing the returned slice changed the list: %q", e.ID)
	}
}
