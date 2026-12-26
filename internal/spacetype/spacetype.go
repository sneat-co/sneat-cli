// Package spacetype compares space types as people type them with the ones
// stored on a user's spaces.
package spacetype

import (
	"strings"

	"github.com/sneat-co/sneat-go-core/coretypes"
)

const (
	Family   = string(coretypes.SpaceTypeFamily)
	Personal = string(coretypes.SpaceTypePersonal)
)

// Canonical lower-cases a type and replaces a legacy name with the current one:
// a personal space was called "private" until the type was renamed.
func Canonical(spaceType string) string {
	return string(coretypes.CanonicalSpaceType(coretypes.SpaceType(strings.ToLower(spaceType))))
}

// Of returns the canonical type of a space brief, or "" when it has none.
func Of(brief any) string {
	b, _ := brief.(map[string]any)
	t, _ := b["type"].(string)
	return Canonical(t)
}

// IsPseudoID reports whether id names the user's family or personal space
// rather than being a space ID.
func IsPseudoID(id string) bool {
	t := Canonical(id)
	return t == Family || t == Personal
}
