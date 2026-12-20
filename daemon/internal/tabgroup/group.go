// Package tabgroup defines the group metadata shared by live and saved tabs.
package tabgroup

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

type Definition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func CanonicalID(id string) string {
	u, err := uuid.Parse(id)
	if err != nil || len(id) != 36 {
		return ""
	}
	return u.String()
}

func (d Definition) Normalize() (Definition, bool) {
	d.ID = CanonicalID(d.ID)
	d.Name = strings.TrimSpace(d.Name)
	return d, d.ID != "" && d.Name != "" && d.Name != "未分類" &&
		utf8.ValidString(d.Name) && utf8.RuneCountInString(d.Name) <= 30 &&
		strings.IndexFunc(d.Name, unicode.IsControl) < 0 &&
		!strings.ContainsAny(d.Name, "\u2028\u2029")
}
