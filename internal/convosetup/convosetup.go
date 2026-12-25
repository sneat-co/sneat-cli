// Package convosetup composes the conversational runtime behind `sneat convo`.
//
// It is the CLI's own composition root over the extensions whose backends are
// public, so a scope that another Sneat host offers may be absent here.
package convosetup

import (
	"github.com/sneat-co/calendarius/backend/actions4calendarius"
	"github.com/sneat-co/contactus/backend/actions4contactus"
	"github.com/sneat-co/listus/backend/actions4listus"
	"github.com/sneat-co/sneat-ext-contracts/calendarius/convo4calendarius"
	"github.com/sneat-co/sneat-go-core/convo/convollm/llmmock"
	"github.com/sneat-co/sneat-go-core/convo/convoruntime"
	"github.com/sneat-co/trackus/backend/actions4trackus"
)

// NewCatalogRegistry composes the catalogs the CLI registers: the standard set,
// then any additional ones. The order is the order the actions are listed in.
//
// Calendarius takes its service as an argument; the Contactus and Trackus
// services are package-level globals that the caller binds.
func NewCatalogRegistry(calendar convo4calendarius.Service, additional ...convoruntime.Catalog) (*convoruntime.Registry, error) {
	catalogs := append([]convoruntime.Catalog{
		actions4contactus.Catalog(),
		actions4calendarius.Catalog(calendar),
		actions4listus.Catalog(),
		actions4trackus.Catalog(),
	}, additional...)
	return convoruntime.NewRegistry(catalogs...)
}

// NewMockRuntime builds a runtime over the same catalogs whose interpreter is
// the deterministic mock LLM, seeded with the rules each extension declares.
// Without those rules a mock client understands nothing at all.
func NewMockRuntime(calendar convo4calendarius.Service, additional ...convoruntime.Catalog) (*convoruntime.Runtime, error) {
	registry, err := NewCatalogRegistry(calendar, additional...)
	if err != nil {
		return nil, err
	}
	llm := llmmock.NewClient(
		llmmock.WithCatalogRules(registry.Rules(nil), registry.RuleFuncs(nil)),
		llmmock.WithScopedCatalogRules(registry.ScopedRuleFuncs(nil)),
	)
	return convoruntime.NewWithRegistry(llm, registry)
}
