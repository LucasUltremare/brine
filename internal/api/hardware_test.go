package api

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/hwinfo"
)

// hwSource is a machine with 16 GiB of RAM and one NVIDIA card.
type hwSource struct{ runs int }

func (*hwSource) ReadFile(name string) ([]byte, error) {
	if name == "/proc/meminfo" {
		return []byte("MemTotal: 16777216 kB\nMemAvailable: 8388608 kB\n"), nil
	}
	return nil, os.ErrNotExist
}
func (*hwSource) Glob(string) ([]string, error) { return nil, nil }
func (*hwSource) Exists(string) bool            { return false }
func (s *hwSource) Run(_ context.Context, bin string, _ ...string) ([]byte, error) {
	s.runs++
	if bin == "nvidia-smi" {
		return []byte("NVIDIA GeForce RTX 3060, 12288, 11000, 550.54.14\n"), nil
	}
	return nil, hwinfo.ErrNotFound
}

func TestLocalAIHardware(t *testing.T) {
	e := newPairEnv(t)
	const lan = "192.168.1.20:7433"
	dev := e.pairAs("view", "TV")

	if w := e.do("GET", lan, "/api/v1/local-ai/hardware", dev, ""); w.Code != 409 {
		t.Fatalf("without a detector: %d", w.Code)
	}
	src := &hwSource{}
	e.srv.Hardware = &hwinfo.Detector{Src: src, GOOS: "linux", GOARCH: "amd64", TTL: time.Minute, Now: time.Now}

	// A view-only device may read it.
	w := e.do("GET", lan, "/api/v1/local-ai/hardware", dev, "")
	if w.Code != 200 {
		t.Fatalf("viewer: %d %s", w.Code, w.Body)
	}
	var r hwinfo.Report
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Backend != "cuda" || r.Memory.TotalBytes != 16<<30 || len(r.GPUs) != 1 || r.VRAMTotalBytes != 12288<<20 {
		t.Fatalf("report: %s", w.Body)
	}
	runs := src.runs
	e.do("GET", lan, "/api/v1/local-ai/hardware", dev, "")
	if src.runs != runs {
		t.Errorf("second read was not cached: %d runs", src.runs)
	}
	// Only GET: anything else is not a route.
	if w := e.do("POST", "127.0.0.1:7433", "/api/v1/local-ai/hardware", e.owner, ""); w.Code != 405 {
		t.Errorf("POST: %d", w.Code)
	}
	if w := e.do("GET", "127.0.0.1:7433", "/api/v1/local-ai/hardware?refresh=1", e.owner, ""); w.Code != 200 {
		t.Errorf("refresh: %d", w.Code)
	}
}
