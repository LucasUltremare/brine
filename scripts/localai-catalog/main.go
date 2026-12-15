// localai-catalog reads the facts of each model in Brine's curated list of
// local models (internal/localai/catalog.json) from the Ollama registry and
// writes them back: size, family, parameters, quantization, tool calling,
// and the layers and attention heads that decide the context's memory.
//
//	go run ./scripts/localai-catalog [-file PATH] [-check]
//
// -check changes nothing and fails when a model is gone or its facts
// changed. It needs the network, so it is not part of the tests.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/LucasUltremare/brine/internal/localai"
)

func main() {
	file := flag.String("file", "internal/localai/catalog.json", "the catalog to update")
	check := flag.Bool("check", false, "only check; exit 1 if anything differs")
	flag.Parse()
	if err := run(*file, *check); err != nil {
		fmt.Fprintln(os.Stderr, "localai-catalog:", err)
		os.Exit(1)
	}
}

func run(file string, check bool) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	c, err := localai.ParseCatalog(b)
	if err != nil {
		return err
	}
	reg := &localai.Registry{}
	failed, changed := 0, 0
	for i, e := range c.Models {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		f, err := reg.Lookup(ctx, e.Name)
		cancel()
		if err != nil {
			fmt.Printf("%-28s FAILED: %v\n", e.Name, err)
			failed++
			continue
		}
		if f.KVBytesPerToken == 0 {
			fmt.Printf("%-28s FAILED: no attention shape in its metadata\n", e.Name)
			failed++
			continue
		}
		mark := "ok"
		if f != e.Facts {
			mark, changed = "changed", changed+1
		}
		fmt.Printf("%-28s %-7s %6.1f GB  %-6s %-7s tools=%-5v ctx=%d kv=%d B/token\n", e.Name, mark,
			float64(f.SizeBytes)/1e9, f.Params, f.Quant, f.Tools, f.ContextMax, f.KVBytesPerToken)
		c.Models[i].Facts = f
	}
	if failed > 0 {
		return fmt.Errorf("%d models could not be read; fix or remove them", failed)
	}
	if check {
		if changed > 0 {
			return fmt.Errorf("%d models changed in the registry; run without -check", changed)
		}
		return nil
	}
	if changed > 0 {
		c.Checked = time.Now().UTC().Format(time.DateOnly)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c); err != nil {
		return err
	}
	return os.WriteFile(file, out.Bytes(), 0o644)
}
