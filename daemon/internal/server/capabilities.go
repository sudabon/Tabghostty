// Tabghostty: daemon capabilities announcement (openspec/changes/add-capabilities-handshake
// design D3–D4, spec bundled-daemon "Capabilities announcement"). Not part of upstream
// webtabinal; see daemon/UPSTREAM.md for the matching changes in ws.go (sending the initial
// hello frame before sessions) and server.go (registering GET /api/capabilities).
//
// How to add a capability value in a later change (design D4):
//  1. Append one capabilityEntry (value string + enabled predicate) to capabilityEntries.
//     Each value must match `^[a-z0-9_]+(:\S+)?$` (`<name>` or `<name>:<version>`).
//  2. Document the value's meaning and fallback behavior (when absent) as an ADDED
//     requirement in that feature's capability spec. Do not modify "Capabilities
//     announcement" or "Capabilities handshake".
//  3. Add tests covering both the announced and omitted conditions; the format,
//     uniqueness, and sorting checks in capabilities_test.go apply automatically.
//  4. Gate client behavior on SessionStore.capabilities.

package server

import (
	"net/http"
	"sort"
)

type capabilityEntry struct {
	value   string
	enabled func(*Hub) bool
}

// capabilityEntries declares every capability value this daemon can announce and
// the condition under which the running build and configuration support it.
// Empty in add-capabilities-handshake; later changes append entries here.
var capabilityEntries = []capabilityEntry{}

// capabilities returns the sorted, deduplicated capability values supported by
// the running build and current configuration. The returned slice is always
// non-nil so JSON marshaling emits [] rather than null.
func (h *Hub) capabilities() []string {
	return collectCapabilities(h, capabilityEntries)
}

func collectCapabilities(h *Hub, entries []capabilityEntry) []string {
	seen := make(map[string]struct{}, len(entries))
	caps := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.enabled != nil && !entry.enabled(h) {
			continue
		}
		if _, dup := seen[entry.value]; dup {
			continue
		}
		seen[entry.value] = struct{}{}
		caps = append(caps, entry.value)
	}
	sort.Strings(caps)
	return caps
}

func (s *Server) handleGetCapabilities(w http.ResponseWriter, _ *http.Request) {
	caps := []string{}
	if s.hub != nil {
		caps = s.hub.capabilities()
	}
	writeJSON(w, http.StatusOK, map[string]any{"caps": caps})
}
