package hwinfo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
)

func detectLinux(ctx context.Context, src Source, r *Report) {
	if src.Exists("/run/.containerenv") || src.Exists("/.dockerenv") {
		r.InContainer = true
		r.warn("Brine runs inside a container: this is the container's view of the hardware, which may hide GPUs or limit memory")
	}
	if b, err := src.ReadFile("/proc/cpuinfo"); err != nil {
		r.warn("could not read /proc/cpuinfo: " + err.Error())
	} else {
		r.CPU = parseCPUInfo(b)
	}
	if b, err := src.ReadFile("/proc/meminfo"); err != nil {
		r.warn("could not read /proc/meminfo: " + err.Error())
	} else {
		r.Memory = parseMemInfo(b)
		if r.Memory.TotalBytes == 0 {
			r.warn("/proc/meminfo has no MemTotal")
		}
	}

	nv := nvidiaGPUs(ctx, src, r)
	amd := rocmGPUs(ctx, src, r)
	// sysfs fills in what the vendor tools did not report.
	for _, g := range sysfsGPUs(src) {
		switch {
		case g.Vendor == VendorNVIDIA && len(nv) > 0, g.Vendor == VendorAMD && len(amd) > 0:
			continue
		case g.Vendor == VendorNVIDIA:
			r.warn("NVIDIA GPU found but nvidia-smi did not report it: install or fix the NVIDIA driver to use CUDA")
		}
		r.GPUs = append(r.GPUs, g)
	}
	r.GPUs = append(append(nv, amd...), r.GPUs...)
}

// parseCPUInfo reads /proc/cpuinfo (x86 and ARM layouts).
func parseCPUInfo(b []byte) CPU {
	var c CPU
	cores := map[[2]string]bool{}
	var physID string
	flags := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			c.Threads++
		case "model name", "Model", "Hardware", "cpu model":
			if c.Model == "" {
				c.Model = v
			}
		case "physical id":
			physID = v
		case "core id":
			cores[[2]string{physID, v}] = true
		case "flags", "Features":
			for _, f := range strings.Fields(v) {
				flags[f] = true
			}
		}
	}
	c.Cores = len(cores)
	if c.Cores == 0 || c.Cores > c.Threads {
		c.Cores = c.Threads
	}
	c.Flags = vectorFlags(flags)
	return c
}

// vectorFlags keeps the extensions that decide which CPU build runs.
func vectorFlags(have map[string]bool) []string {
	out := []string{}
	add := func(name string, keys ...string) {
		for _, k := range keys {
			if have[k] {
				out = append(out, name)
				return
			}
		}
	}
	add("avx", "avx", "AVX1.0", "AVX")
	add("avx2", "avx2", "AVX2")
	add("avx512", "avx512f", "AVX512F")
	add("fma", "fma", "FMA")
	add("f16c", "f16c", "F16C")
	add("neon", "asimd", "neon", "NEON")
	return out
}

// parseMemInfo reads MemTotal and MemAvailable (kB) from /proc/meminfo.
func parseMemInfo(b []byte) Memory {
	var m Memory
	var free, buffers, cached uint64
	for line := range strings.Lines(string(b)) {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		n *= 1024
		switch k {
		case "MemTotal":
			m.TotalBytes = n
		case "MemAvailable":
			m.AvailableBytes = n
		case "MemFree":
			free = n
		case "Buffers":
			buffers = n
		case "Cached":
			cached = n
		}
	}
	if m.AvailableBytes == 0 { // kernels before 3.14
		m.AvailableBytes = free + buffers + cached
	}
	return m
}

const mib = 1 << 20

func nvidiaGPUs(ctx context.Context, src Source, r *Report) []GPU {
	out, err := src.Run(ctx, "nvidia-smi", "--query-gpu=name,memory.total,memory.free,driver_version", "--format=csv,noheader,nounits")
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		r.warn("nvidia-smi: " + err.Error())
		return nil
	}
	gs, err := parseNvidiaSMI(out)
	if err != nil {
		r.warn("could not read nvidia-smi output: " + err.Error())
	}
	return gs
}

// parseNvidiaSMI reads `nvidia-smi --query-gpu=name,memory.total,memory.free,
// driver_version --format=csv,noheader,nounits` (sizes in MiB).
func parseNvidiaSMI(b []byte) ([]GPU, error) {
	rd := csv.NewReader(bytes.NewReader(b))
	rd.TrimLeadingSpace = true
	rd.FieldsPerRecord = -1
	recs, err := rd.ReadAll()
	if err != nil {
		return nil, err
	}
	var gs []GPU
	for _, rec := range recs {
		if len(rec) < 4 {
			continue
		}
		g := GPU{Vendor: VendorNVIDIA, Name: strings.TrimSpace(rec[0]), Driver: strings.TrimSpace(rec[3])}
		g.VRAMTotalBytes = parseMiB(rec[1])
		g.VRAMFreeBytes = parseMiB(rec[2])
		gs = append(gs, g)
	}
	return gs, nil
}

// parseMiB reads a MiB count; "[N/A]" and friends give 0 (unknown).
func parseMiB(s string) uint64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n < 0 {
		return 0
	}
	return uint64(n * mib)
}

func rocmGPUs(ctx context.Context, src Source, r *Report) []GPU {
	out, err := src.Run(ctx, "rocm-smi", "--showproductname", "--showmeminfo", "vram", "--json")
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil && len(bytes.TrimSpace(out)) == 0 {
		r.warn("rocm-smi: " + err.Error())
		return nil
	}
	gs, perr := parseROCmSMI(out)
	if perr != nil {
		r.warn("could not read rocm-smi output: " + perr.Error())
	}
	return gs
}

// parseROCmSMI reads `rocm-smi --showproductname --showmeminfo vram --json`.
// Key spelling changed between ROCm releases, so keys match case-insensitively.
func parseROCmSMI(b []byte) ([]GPU, error) {
	var raw map[string]map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	cards := make([]string, 0, len(raw))
	for k := range raw {
		if strings.HasPrefix(strings.ToLower(k), "card") {
			cards = append(cards, k)
		}
	}
	slices.SortFunc(cards, func(a, b string) int { return cardNum(a) - cardNum(b) })
	var gs []GPU
	for _, k := range cards {
		f := map[string]string{}
		for fk, fv := range raw[k] {
			if s, ok := fv.(string); ok {
				f[strings.ToLower(strings.TrimSpace(fk))] = strings.TrimSpace(s)
			}
		}
		g := GPU{Vendor: VendorAMD, Driver: "rocm", GFXArch: f["gfx version"]}
		for _, n := range []string{"card series", "marketing name", "card model"} {
			if v := f[n]; v != "" && v != "N/A" {
				g.Name = v
				break
			}
		}
		total, _ := strconv.ParseUint(f["vram total memory (b)"], 10, 64)
		used, _ := strconv.ParseUint(f["vram total used memory (b)"], 10, 64)
		g.VRAMTotalBytes = total
		if total >= used && total > 0 {
			g.VRAMFreeBytes = total - used
		}
		gs = append(gs, g)
	}
	return gs, nil
}

func cardNum(s string) int {
	n, _ := strconv.Atoi(strings.TrimLeft(strings.ToLower(s), "card"))
	return n
}

// sysfsGPUs lists display devices from /sys/class/drm, which works without
// vendor tools (AMD through amdgpu, Intel integrated, NVIDIA without a driver).
func sysfsGPUs(src Source) []GPU {
	cards, _ := src.Glob("/sys/class/drm/card*")
	slices.SortFunc(cards, func(a, b string) int { return cardNum(path.Base(a)) - cardNum(path.Base(b)) })
	var gs []GPU
	for _, c := range cards {
		if strings.Contains(path.Base(c), "-") { // connectors: card0-HDMI-A-1
			continue
		}
		dev := c + "/device/"
		vendor := readTrim(src, dev+"vendor")
		id := readTrim(src, dev+"device")
		var g GPU
		switch vendor {
		case "0x10de":
			g = GPU{Vendor: VendorNVIDIA, Name: "NVIDIA GPU " + id}
		case "0x1002":
			g = GPU{Vendor: VendorAMD, Name: "AMD GPU " + id}
			g.VRAMTotalBytes = readUint(src, dev+"mem_info_vram_total")
			if used := readUint(src, dev+"mem_info_vram_used"); g.VRAMTotalBytes >= used {
				g.VRAMFreeBytes = g.VRAMTotalBytes - used
			}
			// An APU only reserves a small carve-out of system RAM.
			g.Integrated = g.VRAMTotalBytes > 0 && g.VRAMTotalBytes < 1<<30
		case "0x8086":
			g = GPU{Vendor: VendorIntel, Name: "Intel GPU " + id, Integrated: true}
			if t := readUint(src, dev+"mem_info_vram_total"); t > 0 { // Arc with the xe driver
				g.Integrated = false
				g.VRAMTotalBytes = t
			}
		default:
			continue
		}
		if n := readTrim(src, dev+"product_name"); n != "" {
			g.Name = n
		}
		gs = append(gs, g)
	}
	return gs
}

func readTrim(src Source, name string) string {
	b, err := src.ReadFile(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readUint(src Source, name string) uint64 {
	n, _ := strconv.ParseUint(readTrim(src, name), 10, 64)
	return n
}
