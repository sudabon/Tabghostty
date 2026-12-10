//go:build !ghostty

// Tabghostty: the pure-Go daemon has no screen model that can capture, so GET
// /api/sessions/{id}/screen answers 409 screen_unavailable (openspec/changes/add-automation-cli
// design D6). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestPureGoBuildScreenIsUnavailable(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", "?scrollback=true&format=vt&lines=10"} {
		status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodGet, "/api/sessions/"+s.ID+"/screen"+q, "")
		if status != http.StatusConflict || !strings.Contains(string(body), `"error":"screen_unavailable"`) {
			t.Fatalf("screen%s = %d %s, want 409 screen_unavailable", q, status, body)
		}
	}
}
