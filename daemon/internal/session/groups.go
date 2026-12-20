// Tabghostty: add-tab-groups. The same order drives the CLI, grouping and restore.
package session

import (
	"errors"
	"maps"
	"slices"

	"github.com/sudabon/webtabinal/internal/tabgroup"
)

type TabGroup struct {
	tabgroup.Definition
	Members []string `json:"members"`
}

type Layout struct {
	Revision string     `json:"revision"`
	Groups   []TabGroup `json:"groups"`
}

var ErrStaleLayout = errors.New("stale tab layout")

// layoutLocked derives the member lists from order, including after a legacy reorder.
func (m *Manager) layoutLocked() Layout {
	out := Layout{Revision: m.revision, Groups: make([]TabGroup, len(m.groups))}
	if len(m.groups) == 0 {
		return out
	}
	byID := make(map[string]*TabGroup, len(m.groups))
	for i, d := range m.groups {
		out.Groups[i] = TabGroup{d, []string{}}
		byID[d.ID] = &out.Groups[i]
	}
	for _, id := range m.order {
		if group := byID[m.membership[id]]; group != nil {
			group.Members = append(group.Members, id)
		}
	}
	return out
}

// UpdateLayout validates the whole replacement before publishing any part of it.
func (m *Manager) UpdateLayout(revision string, ids []string, groups []TabGroup) error {
	m.mu.Lock()
	err := m.updateLayoutLocked(revision, ids, groups)
	onChange := m.onChange
	m.mu.Unlock()
	if err == nil && onChange != nil {
		onChange()
	}
	return err
}

func (m *Manager) updateLayoutLocked(revision string, ids []string, groups []TabGroup) error {
	if revision == "" || ids == nil || groups == nil {
		return errors.New("missing layout fields")
	}
	if revision != m.revision {
		return ErrStaleLayout
	}
	positions, err := m.validateOrderLocked(ids)
	if err != nil {
		return err
	}
	defs := make([]tabgroup.Definition, 0, len(groups))
	seen := make(map[string]bool, len(groups))
	membership := make(map[string]string)
	for _, g := range groups {
		d, ok := g.Normalize()
		if !ok || seen[d.ID] || g.Members == nil {
			return errors.New("invalid group")
		}
		seen[d.ID] = true
		defs = append(defs, d)
		last := -1
		for _, id := range g.Members {
			i, ok := positions[id]
			if !ok || i <= last || membership[id] != "" {
				return errors.New("invalid group membership")
			}
			membership[id] = d.ID
			last = i
		}
	}
	if !slices.Equal(ids, m.order) || !slices.Equal(defs, m.groups) || !maps.Equal(membership, m.membership) {
		// Do not let even a later reuse of the same UUID reclaim closed tabs.
		for _, h := range m.hidden {
			if !seen[h.groupID] {
				h.groupID = ""
			}
		}
		for i, e := range m.closed.entries {
			if !seen[e.GroupID] {
				m.closed.entries[i].GroupID = ""
			}
		}
		m.groups, m.membership = defs, membership
		m.order = slices.Clone(ids)
		m.reindexLocked()
	}
	return nil
}

func (m *Manager) takeGroupLocked(id string) string {
	group := m.membership[id]
	delete(m.membership, id)
	return group
}

func (m *Manager) restoreGroupLocked(id, group string) {
	if group == "" {
		return
	}
	for _, d := range m.groups {
		if d.ID == group {
			m.membership[id] = group
			return
		}
	}
}

// RestoreGroups installs the validated catalog once, before accepting clients.
// A shell can already have exited and disappeared during startup.
func (m *Manager) RestoreGroups(defs []tabgroup.Definition, members map[string]string) {
	if len(defs) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.groups = slices.Clone(defs)
	m.membership = make(map[string]string)
	for _, id := range m.order {
		m.restoreGroupLocked(id, members[id])
	}
	m.reindexLocked()
}
