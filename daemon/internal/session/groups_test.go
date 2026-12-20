package session

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/sudabon/webtabinal/internal/tabgroup"
)

func testGroup(name string, members ...string) TabGroup {
	return TabGroup{tabgroup.Definition{ID: uuid.NewString(), Name: name}, append([]string{}, members...)}
}

func layoutOf(m *Manager) Layout {
	_, layout := m.ListWithLayout()
	return layout
}

func setGroups(t *testing.T, m *Manager, groups ...TabGroup) Layout {
	t.Helper()
	if err := m.UpdateLayout(layoutOf(m).Revision, append([]string{}, listIDs(m)...), append([]TabGroup{}, groups...)); err != nil {
		t.Fatal(err)
	}
	return layoutOf(m)
}

func TestGroupCatalog(t *testing.T) {
	m := undoManager(t, "")
	initial := layoutOf(m)
	if initial.Revision == "" || initial.Revision == layoutOf(undoManager(t, "")).Revision || initial.Groups == nil {
		t.Fatal(initial)
	}
	x, y := testGroup("  API  "), testGroup(strings.Repeat("😀", 30))
	first := setGroups(t, m, x, y)
	x.Name = "API"
	if !reflect.DeepEqual(first.Groups, []TabGroup{x, y}) || first.Revision == initial.Revision {
		t.Fatal(first)
	}
	x.Name = "改"
	second := setGroups(t, m, x, y)
	if second.Revision == first.Revision || !reflect.DeepEqual(second.Groups, []TabGroup{x, y}) {
		t.Fatal(second)
	}
	for _, name := range []string{"", " 　 ", " 未分類 ", "a\nb", "a\x00b", "a\u2028b", strings.Repeat("😀", 31)} {
		if m.UpdateLayout(second.Revision, []string{}, []TabGroup{testGroup(name)}) == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	invalid := x
	invalid.ID = "no"
	for _, groups := range [][]TabGroup{{invalid}, {x, x}, {x, {Definition: tabgroup.Definition{ID: strings.ToUpper(x.ID), Name: "other"}, Members: []string{}}}} {
		if m.UpdateLayout(second.Revision, []string{}, groups) == nil {
			t.Fatal(groups)
		}
	}
	if !reflect.DeepEqual(second, layoutOf(m)) {
		t.Fatal("invalid update committed")
	}
	if got := setGroups(t, m); len(got.Groups) != 0 || got.Revision == second.Revision {
		t.Fatal(got)
	}
}

func TestAtomicGroupUpdates(t *testing.T) {
	m := undoManager(t, "")
	a, b, h := mustCreate(t, m, "").ID, mustCreate(t, m, "").ID, mustCreate(t, m, "").ID
	if err := m.Delete(h); err != nil {
		t.Fatal(err)
	}
	g := testGroup("X", a)
	base := setGroups(t, m, g)
	g.Members = []string{a, b}
	changed := setGroups(t, m, g)
	if changed.Revision == base.Revision || !slices.Equal(listIDs(m), []string{a, b}) {
		t.Fatal(changed)
	}
	if _, err := m.SetMemo(a, "new"); err != nil || setGroups(t, m, g).Revision != changed.Revision {
		t.Fatal("unrelated revision change")
	}
	m.SetHooks(func() { _ = layoutOf(m) }, nil, nil, nil)
	if err := m.UpdateLayout(base.Revision, []string{b, a}, []TabGroup{}); !errors.Is(err, ErrStaleLayout) {
		t.Fatal(err)
	}
	for _, ids := range [][]string{{a, a}, {a}, {a, h}, {a, "missing"}, nil} {
		if m.UpdateLayout(changed.Revision, ids, []TabGroup{}) == nil || m.Reorder(ids) == nil {
			t.Fatal(ids)
		}
	}
	for _, groups := range [][]TabGroup{nil, {g}, {testGroup("Y", a, a)}, {testGroup("Y", h)}, {testGroup("Y", b), testGroup("Z", b)}} {
		if m.UpdateLayout(changed.Revision, []string{b, a}, groups) == nil {
			t.Fatal(groups)
		}
	}
	if !reflect.DeepEqual(changed, layoutOf(m)) || !slices.Equal(listIDs(m), []string{a, b}) {
		t.Fatal("partial change")
	}
	if err := m.Reorder([]string{b, a}); err != nil {
		t.Fatal(err)
	}
	got := layoutOf(m)
	if got.Revision == changed.Revision || !slices.Equal(got.Groups[0].Members, []string{b, a}) {
		t.Fatal(got)
	}
	if err := m.UpdateLayout(got.Revision, []string{a, b}, []TabGroup{testGroup("Z", b)}); err != nil {
		t.Fatal(err)
	}
	list, next := m.ListWithLayout()
	if list[0].ID != a || list[0].Order != 0 || !slices.Equal(next.Groups[0].Members, []string{b}) {
		t.Fatal(list, next)
	}
}

func TestConcurrentGroupSnapshots(t *testing.T) {
	m := undoManager(t, "")
	a := mustCreate(t, m, "").ID
	setGroups(t, m, testGroup("X", a))
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 8 {
			s, err := m.Create("")
			if err != nil {
				t.Error(err)
				return
			}
			if err := m.Delete(s.ID); err != nil {
				t.Error(err)
				return
			}
			m.expire(hiddenOf(t, m, s.ID))
		}
	})
	wg.Go(func() {
		for range 500 {
			list, l := m.ListWithLayout()
			var ids []string
			for _, s := range list {
				ids = append(ids, s.ID)
			}
			slices.Reverse(ids)
			l.Groups[0].Members = ids
			if err := m.UpdateLayout(l.Revision, ids, l.Groups); err != nil && !errors.Is(err, ErrStaleLayout) {
				t.Error(err)
				return
			}
		}
	})
	for range 500 {
		list, l := m.ListWithLayout()
		i := 0
		for pos, s := range list {
			if s.Order != pos {
				t.Fatal(list)
			}
			if i < len(l.Groups[0].Members) && s.ID == l.Groups[0].Members[i] {
				i++
			}
		}
		if i != len(l.Groups[0].Members) || !slices.Contains(l.Groups[0].Members, a) {
			t.Fatal(list, l)
		}
	}
	wg.Wait()
}

func TestRestartTransfersOnlyOriginalGroup(t *testing.T) {
	m := undoManager(t, "")
	s := mustCreate(t, m, t.TempDir())
	memo, muted := "CI", true
	if err := s.Patch(&memo, &muted); err != nil {
		t.Fatal(err)
	}
	setGroups(t, m, testGroup("X", s.ID))
	d, err := m.Duplicate(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := mustCreate(t, m, s.Info().Cwd)
	if !slices.Equal(layoutOf(m).Groups[0].Members, []string{s.ID}) || d.Info().Memo != "" || d.Info().NotificationsMuted {
		t.Fatal("duplicate inherited state")
	}
	s.mu.Lock()
	s.State = StateExited
	s.mu.Unlock()
	r, err := m.Restart(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == s.ID || !slices.Equal(listIDs(m), []string{r.ID, d.ID, n.ID}) || !slices.Equal(layoutOf(m).Groups[0].Members, []string{r.ID}) || r.Info().Memo != memo || !r.Info().NotificationsMuted {
		t.Fatal(r.Info(), layoutOf(m))
	}
}
