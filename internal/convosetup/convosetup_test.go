package convosetup

import (
	"slices"
	"testing"

	"github.com/sneat-co/trackus/backend/actions4trackus"
)

func TestNewCatalogRegistryComposesThePublicCatalogsInOrder(t *testing.T) {
	registry, err := NewCatalogRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, catalog := range registry.Describe(nil) {
		ids = append(ids, catalog.ID)
	}
	if want := []string{"contactus", "calendarius", "listus", "trackus"}; !slices.Equal(ids, want) {
		t.Fatalf("catalogs = %v, want %v", ids, want)
	}
}

func TestNewMockRuntime(t *testing.T) {
	runtime, err := NewMockRuntime(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(runtime.ActionDefs([]string{"trackus"})) == 0 {
		t.Error("the runtime offers no Trackus actions")
	}
}

func TestNewMockRuntimeRejectsADuplicateCatalog(t *testing.T) {
	duplicate := actions4trackus.Catalog()
	if _, err := NewMockRuntime(nil, duplicate); err == nil {
		t.Fatal("a catalog registered twice was accepted")
	}
}
