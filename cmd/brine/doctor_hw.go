package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/LucasUltremare/brine/internal/hwinfo"
)

// doctorHardware prints what this computer offers local AI (beta). It never
// counts as a problem: Brine works without local AI.
func doctorHardware(ctx context.Context) {
	fmt.Println("Local AI (beta):")
	lines, warnings := hardwareLines(hwinfo.New().Get(ctx, false))
	for _, l := range lines {
		fmt.Println("  ✓ " + l)
	}
	for _, w := range warnings {
		fmt.Println("  ! " + w)
	}
}

// hardwareLines turns a report into doctor lines and warnings.
func hardwareLines(r hwinfo.Report) (lines, warnings []string) {
	cpu := r.CPU.Model
	if cpu == "" {
		cpu = "unknown model"
	}
	var parts []string
	if r.CPU.Cores > 0 {
		parts = append(parts, fmt.Sprintf("%d cores", r.CPU.Cores))
	}
	if r.CPU.Threads > 0 && r.CPU.Threads != r.CPU.Cores {
		parts = append(parts, fmt.Sprintf("%d threads", r.CPU.Threads))
	}
	if len(r.CPU.Flags) > 0 {
		parts = append(parts, strings.Join(r.CPU.Flags, " "))
	}
	if len(parts) > 0 {
		cpu += " (" + strings.Join(parts, ", ") + ")"
	}
	lines = append(lines, "CPU: "+cpu)
	if r.Memory.TotalBytes > 0 {
		lines = append(lines, "RAM: "+sizeWithFree(r.Memory.TotalBytes, r.Memory.AvailableBytes))
	}
	for _, g := range r.GPUs {
		l := "GPU: " + g.Name
		switch {
		case g.UnifiedMemory:
			l += " (unified memory)"
		case g.Integrated:
			l += " (integrated)"
		case g.VRAMTotalBytes > 0:
			l += " (" + sizeWithFree(g.VRAMTotalBytes, g.VRAMFreeBytes) + " VRAM)"
		}
		lines = append(lines, l)
	}
	if len(r.GPUs) == 0 {
		lines = append(lines, "GPU: none found")
	}
	b := "Likely backend: " + r.Backend
	if r.VRAMTotalBytes > 0 {
		b += " (" + gib(r.VRAMTotalBytes) + " for models)"
	} else if r.Backend == hwinfo.BackendCPU {
		b += " (models run in RAM, slower)"
	}
	lines = append(lines, b)
	return lines, r.Warnings
}

func sizeWithFree(total, free uint64) string {
	if free == 0 {
		return gib(total)
	}
	return gib(total) + ", " + gib(free) + " free"
}

func gib(n uint64) string { return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30)) }
