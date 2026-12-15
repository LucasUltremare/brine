package main

import (
	"testing"

	"github.com/LucasUltremare/brine/internal/hwinfo"
	"github.com/LucasUltremare/brine/internal/localai"
)

const giB = 1 << 30

func TestLocalAIMachine(t *testing.T) {
	cases := []struct {
		name   string
		in     hwinfo.Report
		want   localai.Machine
		budget int64
	}{
		{"mac", hwinfo.Report{Backend: hwinfo.BackendMetal, CPU: hwinfo.CPU{Model: "Apple M2", Cores: 8},
			Memory:         hwinfo.Memory{TotalBytes: 32 * giB, AvailableBytes: 20 * giB},
			GPUs:           []hwinfo.GPU{{Vendor: hwinfo.VendorApple, Name: "Apple M2", UnifiedMemory: true, Integrated: true, VRAMTotalBytes: 32 * giB}},
			VRAMTotalBytes: 32 * giB},
			localai.Machine{Backend: localai.BackendMetal, CPU: "Apple M2", Cores: 8, GPU: "Apple M2",
				RAMTotal: 32 * giB, RAMAvailable: 20 * giB, VRAMTotal: 32 * giB}, 32 * giB / 3 * 2},
		{"two nvidia", hwinfo.Report{Backend: hwinfo.BackendCUDA, CPU: hwinfo.CPU{Threads: 16},
			Memory: hwinfo.Memory{TotalBytes: 64 * giB, AvailableBytes: 40 * giB},
			GPUs: []hwinfo.GPU{{Vendor: hwinfo.VendorIntel, Name: "UHD", Integrated: true},
				{Vendor: hwinfo.VendorNVIDIA, Name: "RTX 4090"}, {Vendor: hwinfo.VendorNVIDIA, Name: "RTX 4090"}},
			VRAMTotalBytes: 48 * giB, VRAMFreeBytes: 40 * giB},
			localai.Machine{Backend: localai.BackendCUDA, Cores: 16, GPU: "RTX 4090 ×2",
				RAMTotal: 64 * giB, RAMAvailable: 40 * giB, VRAMTotal: 48 * giB, VRAMFree: 40 * giB}, 48*giB - 48*giB/20},
		{"amd without rocm", hwinfo.Report{Backend: hwinfo.BackendCPU, Memory: hwinfo.Memory{TotalBytes: 16 * giB},
			GPUs: []hwinfo.GPU{{Vendor: hwinfo.VendorAMD, Name: "RX 7900", VRAMTotalBytes: 24 * giB}}},
			localai.Machine{Backend: localai.BackendCPU, RAMTotal: 16 * giB}, 0},
		{"unknown backend", hwinfo.Report{Backend: "vulkan", VRAMTotalBytes: 8 * giB},
			localai.Machine{Backend: localai.BackendCPU}, 0},
	}
	for _, c := range cases {
		got := localAIMachine(c.in)
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
		if b := got.Budget().GPUBudget; b != c.budget {
			t.Errorf("%s: budget %d, want %d", c.name, b, c.budget)
		}
	}
}
