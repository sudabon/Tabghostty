package server

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/sudabon/webtabinal/internal/session"
)

func groupRequest(revision, name string) string {
	return fmt.Sprintf(`{"revision":%q,"ids":[],"groups":[{"id":"556359ef-8d51-4bfb-8d6a-17b2eb01cfb1","name":%q,"members":[]}]}`, revision, name)
}

func TestTabGroupsAPI(t *testing.T) {
	srv, store, m, _ := newCapabilitiesTestServer(t)
	token := store.AuthToken()
	status, body := apiRequest(t, srv, token, "GET", "/api/capabilities", "")
	var caps struct{ Caps []string }
	if status != 200 || json.Unmarshal(body, &caps) != nil || !slices.Contains(caps.Caps, "tab_groups") {
		t.Fatal(string(body))
	}
	_, l := m.ListWithLayout()
	first := groupRequest(l.Revision, "A")
	for _, tc := range []struct {
		token, body string
		status      int
	}{
		{"", first, 401}, {token, "{}", 400}, {token, first + "{}", 400}, {token, groupRequest(l.Revision, "未分類"), 400}, {token, first, 204}, {token, first, 409},
	} {
		_, before := m.ListWithLayout()
		status, data := apiRequest(t, srv, tc.token, "PUT", "/api/tab-groups", tc.body)
		_, after := m.ListWithLayout()
		if status != tc.status || (status != 204 && !reflect.DeepEqual(before, after)) {
			t.Fatal(status, string(data), before, after)
		}
	}
}

func readGroupFrame(t *testing.T, c *websocket.Conn) session.Layout {
	t.Helper()
	data, _ := readTextJSONFrame(t, c)
	var frame struct {
		T      string
		List   []session.Info
		Layout session.Layout `json:"tab_groups"`
	}
	if json.Unmarshal(data, &frame) != nil || frame.T != "sessions" || frame.List == nil || len(frame.List) != 0 || frame.Layout.Revision == "" || frame.Layout.Groups == nil {
		t.Fatal(string(data))
	}
	return frame.Layout
}

func TestPeersRaceAndRenameEmptyGroup(t *testing.T) {
	srv, store, m, h := newCapabilitiesTestServer(t)
	token := store.AuthToken()
	peers := []*websocket.Conn{dialCapabilitiesWS(t, srv, token), dialCapabilitiesWS(t, srv, token)}
	_, base := m.ListWithLayout()
	for _, c := range peers {
		_, hello := readTextJSONFrame(t, c)
		if !slices.Contains(anyStrings(hello["caps"]), "tab_groups") || !reflect.DeepEqual(readGroupFrame(t, c), base) {
			t.Fatal(hello)
		}
	}
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range peers {
		wg.Go(func() {
			status[i], _ = apiRequest(t, srv, token, "PUT", "/api/tab-groups", groupRequest(base.Revision, fmt.Sprint(i)))
		})
	}
	wg.Wait()
	slices.Sort(status)
	if !slices.Equal(status, []int{204, 409}) {
		t.Fatal(status)
	}
	_, next := m.ListWithLayout()
	if code, _ := apiRequest(t, srv, token, "PUT", "/api/tab-groups", groupRequest(next.Revision, "Renamed")); code != 204 {
		t.Fatal(code)
	}
	for _, c := range peers {
		if !reflect.DeepEqual(readGroupFrame(t, c), next) || readGroupFrame(t, c).Groups[0].Name != "Renamed" {
			t.Fatal("broadcast order")
		}
	}
	h.events.mu.Lock()
	defer h.events.mu.Unlock()
	if h.events.seq != 0 {
		t.Fatal("layout triggered CLI events")
	}
}

func TestLayoutDuringInitialSync(t *testing.T) {
	srv, store, m, _ := newCapabilitiesTestServer(t)
	token := store.AuthToken()
	// Race client registration against a real catalog change. The initial
	// frame may already include it. A queued older snapshot must never follow.
	var wg sync.WaitGroup
	wg.Go(func() {
		_, l := m.ListWithLayout()
		code, _ := apiRequest(t, srv, token, "PUT", "/api/tab-groups", groupRequest(l.Revision, "initial"))
		if code != 204 {
			t.Error(code)
		}
	})
	c := dialCapabilitiesWS(t, srv, token)
	wg.Wait()
	_, hello := readTextJSONFrame(t, c)
	if hello["t"] != "hello" {
		t.Fatal(hello)
	}
	_, l := m.ListWithLayout()
	for i := range 5 {
		if code, _ := apiRequest(t, srv, token, "PUT", "/api/tab-groups", groupRequest(l.Revision, fmt.Sprint(i))); code != 204 {
			t.Fatal(code)
		}
		_, l = m.ListWithLayout()
	}
	got := readGroupFrame(t, c)
	if len(got.Groups) == 0 {
		got = readGroupFrame(t, c)
	}
	if len(got.Groups) != 1 || got.Groups[0].Name != "initial" {
		t.Fatal(got)
	}
	for i := 0; i < 5; {
		got = readGroupFrame(t, c)
		if i == 0 && len(got.Groups) == 1 && got.Groups[0].Name == "initial" {
			continue
		}
		if len(got.Groups) != 1 || got.Groups[0].Name != fmt.Sprint(i) {
			t.Fatal(i, got)
		}
		i++
	}
}
