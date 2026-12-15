package main

import (
	"slices"
	"testing"

	"github.com/LucasUltremare/brine/internal/hwinfo"
)

func TestHardwareLines(t *testing.T) {
	r := hwinfo.Report{
		CPU:    hwinfo.CPU{Model: "AMD Ryzen 9 7950X", Cores: 16, Threads: 32, Flags: []string{"avx", "avx2"}},
		Memory: hwinfo.Memory{TotalBytes: 64 << 30, AvailableBytes: 40 << 30},
		GPUs: []hwinfo.GPU{
			{Name: "NVIDIA GeForce RTX 4090", VRAMTotalBytes: 24 << 30, VRAMFreeBytes: 23 << 30},
			{Name: "Intel GPU 0x4680", Integrated: true},
		},
		Backend: "cuda", VRAMTotalBytes: 24 << 30, Warnings: []string{"w"},
	}
	lines, warnings := hardwareLines(r)
	want := []string{
		"CPU: AMD Ryzen 9 7950X (16 cores, 32 threads, avx avx2)",
		"RAM: 64.0 GiB, 40.0 GiB free",
		"GPU: NVIDIA GeForce RTX 4090 (24.0 GiB, 23.0 GiB free VRAM)",
		"GPU: Intel GPU 0x4680 (integrated)",
		"Likely backend: cuda (24.0 GiB for models)",
	}
	if !slices.Equal(lines, want) || !slices.Equal(warnings, []string{"w"}) {
		t.Errorf("lines:\n%q\nwant\n%q", lines, want)
	}

	lines, _ = hardwareLines(hwinfo.Report{Backend: "cpu"})
	want = []string{"CPU: unknown model", "GPU: none found", "Likely backend: cpu (models run in RAM, slower)"}
	if !slices.Equal(lines, want) {
		t.Errorf("empty report: %q", lines)
	}
}
