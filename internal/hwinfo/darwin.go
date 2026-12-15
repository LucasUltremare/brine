package hwinfo

import (
	"context"
	"strconv"
	"strings"
)

var darwinSysctls = []string{
	"hw.memsize", "hw.physicalcpu", "hw.logicalcpu", "machdep.cpu.brand_string",
	"machdep.cpu.features", "machdep.cpu.leaf7_features", "hw.optional.arm64",
	"hw.optional.avx1_0", "hw.optional.avx2_0", "hw.optional.avx512f",
}

func detectDarwin(ctx context.Context, src Source, r *Report) {
	// sysctl prints the names it knows and fails on the others (Intel-only
	// names on Apple Silicon and back), so partial output is still used.
	out, err := src.Run(ctx, "sysctl", darwinSysctls...)
	kv := parseSysctl(out)
	if len(kv) == 0 {
		msg := "no output"
		if err != nil {
			msg = err.Error()
		}
		r.warn("sysctl: " + msg)
	}
	r.CPU.Model = kv["machdep.cpu.brand_string"]
	r.CPU.Cores, _ = strconv.Atoi(kv["hw.physicalcpu"])
	r.CPU.Threads, _ = strconv.Atoi(kv["hw.logicalcpu"])
	r.Memory.TotalBytes, _ = strconv.ParseUint(kv["hw.memsize"], 10, 64)
	flags := map[string]bool{}
	for _, f := range strings.Fields(kv["machdep.cpu.features"] + " " + kv["machdep.cpu.leaf7_features"]) {
		flags[f] = true
	}
	for name, flag := range map[string]string{"hw.optional.avx1_0": "avx", "hw.optional.avx2_0": "avx2", "hw.optional.avx512f": "avx512f"} {
		if kv[name] == "1" {
			flags[flag] = true
		}
	}
	appleSilicon := kv["hw.optional.arm64"] == "1" || r.Arch == "arm64"
	if appleSilicon {
		flags["neon"] = true // every Apple Silicon core has it
	}
	r.CPU.Flags = vectorFlags(flags)

	if out, err := src.Run(ctx, "vm_stat"); err != nil {
		r.warn("vm_stat: " + err.Error())
	} else {
		r.Memory.AvailableBytes = parseVMStat(out)
	}

	if appleSilicon {
		name := r.CPU.Model
		if name == "" {
			name = "Apple Silicon"
		}
		r.GPUs = append(r.GPUs, GPU{
			Vendor: VendorApple, Name: name + " GPU", UnifiedMemory: true, Driver: "metal",
			VRAMTotalBytes: r.Memory.TotalBytes, VRAMFreeBytes: r.Memory.AvailableBytes,
		})
		if strings.HasPrefix(r.Arch, "amd64") {
			r.warn("Brine runs under Rosetta: a native arm64 build is needed to use Metal")
		}
	}
}

// parseSysctl reads `name: value` lines.
func parseSysctl(b []byte) map[string]string {
	kv := map[string]string{}
	for line := range strings.Lines(string(b)) {
		k, v, ok := strings.Cut(line, ":")
		if ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return kv
}

// parseVMStat estimates reclaimable memory from vm_stat: free, inactive and
// speculative pages, which macOS hands out without swapping.
func parseVMStat(b []byte) uint64 {
	page := uint64(4096)
	var pages uint64
	for line := range strings.Lines(string(b)) {
		if i := strings.Index(line, "page size of "); i >= 0 {
			if f := strings.Fields(line[i+len("page size of "):]); len(f) > 0 {
				if n, err := strconv.ParseUint(f[0], 10, 64); err == nil && n > 0 {
					page = n
				}
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Pages free", "Pages inactive", "Pages speculative":
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), "."), 10, 64)
			if err == nil {
				pages += n
			}
		}
	}
	return pages * page
}
