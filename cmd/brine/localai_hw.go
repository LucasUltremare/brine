package main

import (
	"strconv"
	"strings"

	"github.com/LucasUltremare/brine/internal/hwinfo"
	"github.com/LucasUltremare/brine/internal/localai"
)

// localAIMachine converts the hardware report into what the local AI (beta)
// fit estimates need. It copies sizes only: localai.Machine.Budget applies
// the GPU limits (macOS's share of unified memory for Metal, the reserve on
// CUDA/ROCm cards).
func localAIMachine(r hwinfo.Report) localai.Machine {
	m := localai.Machine{
		Backend:      backendForLocalAI(r.Backend),
		CPU:          r.CPU.Model,
		Cores:        r.CPU.Cores,
		RAMTotal:     clampInt64(r.Memory.TotalBytes),
		RAMAvailable: clampInt64(r.Memory.AvailableBytes),
	}
	if m.Cores == 0 {
		m.Cores = r.CPU.Threads
	}
	if m.Backend == localai.BackendCPU {
		return m // the GPU sizes only count when a GPU backend runs the model
	}
	m.VRAMTotal = clampInt64(r.VRAMTotalBytes)
	m.VRAMFree = clampInt64(r.VRAMFreeBytes)
	m.GPU = gpuNames(r)
	return m
}

// backendForLocalAI maps hwinfo's backend names onto localai's; anything
// unknown is treated as the CPU, the safe (pessimistic) choice.
func backendForLocalAI(b string) string {
	switch b {
	case hwinfo.BackendCUDA:
		return localai.BackendCUDA
	case hwinfo.BackendROCm:
		return localai.BackendROCm
	case hwinfo.BackendMetal:
		return localai.BackendMetal
	default:
		return localai.BackendCPU
	}
}

// gpuNames names the GPUs the backend uses (the same ones hwinfo added up).
func gpuNames(r hwinfo.Report) string {
	vendor := map[string]string{hwinfo.BackendCUDA: hwinfo.VendorNVIDIA, hwinfo.BackendROCm: hwinfo.VendorAMD,
		hwinfo.BackendMetal: hwinfo.VendorApple}[r.Backend]
	var names []string
	for _, g := range r.GPUs {
		if g.Vendor != vendor || (g.Integrated && r.Backend != hwinfo.BackendMetal) {
			continue
		}
		name := g.Name
		if name == "" {
			name = g.Vendor
		}
		names = append(names, name)
	}
	if len(names) > 1 && allSame(names) {
		return names[0] + " ×" + strconv.Itoa(len(names))
	}
	return strings.Join(names, ", ")
}

func allSame(s []string) bool {
	for _, v := range s[1:] {
		if v != s[0] {
			return false
		}
	}
	return true
}

func clampInt64(v uint64) int64 {
	if v > 1<<63-1 {
		return 1<<63 - 1
	}
	return int64(v)
}
