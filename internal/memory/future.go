package memory

import "context"

// Embedder turns text into a vector, with a local model server the user
// chooses (never with the user's LLM token). No embedder ships; search is
// text plus the graph.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}
