package localai

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
)

// The curated list of recommended models, built into Brine. People choose
// the names and what each is good for (Kind); everything else (Facts) is
// read from the registry by scripts/localai-catalog, never typed by hand:
//
//	go run ./scripts/localai-catalog          # refresh the facts
//	go run ./scripts/localai-catalog -check   # fail if the registry differs
//
//go:embed catalog.json
var catalogJSON []byte

// Kinds of recommended model.
const (
	KindCoding    = "coding"
	KindGeneral   = "general"
	KindReasoning = "reasoning"
)

// CatalogFile is catalog.json.
type CatalogFile struct {
	Version int `json:"version"`
	// Checked is the day the facts were last read from the registry.
	Checked string         `json:"checked"`
	Models  []CatalogEntry `json:"models"`
}

// CatalogEntry is one recommended model.
type CatalogEntry struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	Facts Facts  `json:"facts"`
}

// LoadCatalog reads the built-in list.
func LoadCatalog() (CatalogFile, error) { return ParseCatalog(catalogJSON) }

// ParseCatalog reads and checks a catalog.
func ParseCatalog(b []byte) (CatalogFile, error) {
	var c CatalogFile
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	seen := map[string]bool{}
	for _, e := range c.Models {
		n, err := NormalizeName(e.Name)
		if err != nil || n != e.Name {
			return c, fmt.Errorf("catalog: %q must be a full model name with its tag", e.Name)
		}
		if seen[e.Name] {
			return c, fmt.Errorf("catalog: %s is listed twice", e.Name)
		}
		seen[e.Name] = true
		if e.Title == "" || !slices.Contains([]string{KindCoding, KindGeneral, KindReasoning}, e.Kind) {
			return c, fmt.Errorf("catalog: %s needs a title and a kind", e.Name)
		}
	}
	return c, nil
}
