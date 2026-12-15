// Package hwinfo describes the machine Brine runs on for local AI (beta):
// CPU, memory, GPUs and the inference backend a local runtime such as Ollama
// would most likely use. It only reads (files under /proc and /sys, sysctl,
// nvidia-smi, rocm-smi), never changes anything, and degrades gracefully:
// whatever cannot be found stays empty and a warning says why.
//
// Detection runs in the Brine server process, which runs on the host even
// when sessions run in Podman, so the report is the host's hardware. When
// Brine itself runs inside a container the report says so.
package hwinfo

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Backends a local runtime may use.
const (
	BackendCUDA  = "cuda"
	BackendROCm  = "rocm"
	BackendMetal = "metal"
	BackendCPU   = "cpu"
)

// GPU vendors.
const (
	VendorNVIDIA = "nvidia"
	VendorAMD    = "amd"
	VendorApple  = "apple"
	VendorIntel  = "intel"
)

// Report is one hardware snapshot. Zero sizes mean "unknown".
type Report struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	InContainer bool   `json:"in_container"`
	CPU         CPU    `json:"cpu"`
	Memory      Memory `json:"memory"`
	GPUs        []GPU  `json:"gpus"`
	// Backend is the most likely inference backend: cuda, rocm, metal or cpu.
	Backend string `json:"backend"`
	// VRAMTotalBytes and VRAMFreeBytes add up the GPUs the backend uses
	// (for metal: the unified memory). Zero with the cpu backend.
	VRAMTotalBytes uint64    `json:"vram_total_bytes"`
	VRAMFreeBytes  uint64    `json:"vram_free_bytes"`
	Warnings       []string  `json:"warnings"`
	DetectedAt     time.Time `json:"detected_at"`
}

// CPU describes the processor.
type CPU struct {
	Model string `json:"model"`
	// Cores are physical cores, Threads logical CPUs.
	Cores   int `json:"cores"`
	Threads int `json:"threads"`
	// Flags lists the vector extensions that matter for inference, from
	// avx, avx2, avx512, fma, f16c and neon.
	Flags []string `json:"flags"`
}

// Memory is system RAM.
type Memory struct {
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// GPU is one graphics processor.
type GPU struct {
	Vendor         string `json:"vendor"`
	Name           string `json:"name"`
	VRAMTotalBytes uint64 `json:"vram_total_bytes"`
	VRAMFreeBytes  uint64 `json:"vram_free_bytes"`
	// UnifiedMemory: the GPU shares system RAM (Apple Silicon).
	UnifiedMemory bool `json:"unified_memory"`
	// Integrated: an integrated GPU without dedicated memory.
	Integrated bool   `json:"integrated"`
	Driver     string `json:"driver,omitempty"`
	// GFXArch is the AMD target (gfx1100…), which decides ROCm support.
	GFXArch string `json:"gfx_arch,omitempty"`
}

// Clone returns a deep copy, so a cached report cannot be changed by a caller.
func (r Report) Clone() Report {
	r.GPUs = slices.Clone(r.GPUs)
	r.CPU.Flags = slices.Clone(r.CPU.Flags)
	r.Warnings = slices.Clone(r.Warnings)
	return r
}

// DefaultTTL is how long a report is reused. Total RAM and GPUs rarely
// change; free memory does, so it stays short.
const DefaultTTL = 60 * time.Second

// minRefresh limits forced refreshes, which run nvidia-smi and friends.
const minRefresh = 2 * time.Second

// Detector caches reports. The zero value is not usable; use New.
type Detector struct {
	Src    Source
	GOOS   string
	GOARCH string
	TTL    time.Duration
	Now    func() time.Time

	mu   sync.Mutex
	last *Report
}

// New returns a detector for this computer.
func New() *Detector {
	return &Detector{Src: OSSource{}, GOOS: goos, GOARCH: goarch, TTL: DefaultTTL, Now: time.Now}
}

// Get returns the cached report while it is younger than the TTL, or detects
// again. refresh forces a new detection (at most every couple of seconds).
// Concurrent callers share one detection.
func (d *Detector) Get(ctx context.Context, refresh bool) Report {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.Now()
	if d.last != nil {
		age := now.Sub(d.last.DetectedAt)
		if age < d.TTL && (!refresh || age < minRefresh) {
			return d.last.Clone()
		}
	}
	r := Detect(ctx, d.Src, d.GOOS, d.GOARCH)
	r.DetectedAt = now
	d.last = &r
	return r.Clone()
}

// Detect reads the hardware once, without caching.
func Detect(ctx context.Context, src Source, goos, goarch string) Report {
	r := Report{OS: goos, Arch: goarch}
	switch goos {
	case "linux":
		detectLinux(ctx, src, &r)
	case "darwin":
		detectDarwin(ctx, src, &r)
	default:
		r.warn("hardware detection is not supported on " + goos)
	}
	chooseBackend(src, &r)
	if r.GPUs == nil {
		r.GPUs = []GPU{}
	}
	if r.CPU.Flags == nil {
		r.CPU.Flags = []string{}
	}
	if r.Warnings == nil {
		r.Warnings = []string{}
	}
	return r
}

func (r *Report) warn(msg string) { r.Warnings = append(r.Warnings, msg) }

// chooseBackend picks the backend in Ollama's order of preference and adds
// up the memory of the GPUs it would use.
func chooseBackend(src Source, r *Report) {
	r.Backend = BackendCPU
	pick := func(backend, vendor string) bool {
		var found bool
		for _, g := range r.GPUs {
			if g.Vendor == vendor && !g.Integrated {
				found = true
				r.VRAMTotalBytes += g.VRAMTotalBytes
				r.VRAMFreeBytes += g.VRAMFreeBytes
			}
		}
		if found {
			r.Backend = backend
		}
		return found
	}
	if hasVendor(r.GPUs, VendorNVIDIA) {
		if r.driverOK(VendorNVIDIA) && pick(BackendCUDA, VendorNVIDIA) {
			return
		}
	}
	if hasVendor(r.GPUs, VendorAMD) && r.OS == "linux" {
		if src.Exists("/dev/kfd") {
			if pick(BackendROCm, VendorAMD) {
				return
			}
		} else {
			r.warn("AMD GPU found but the ROCm kernel driver (/dev/kfd) is not available: local AI would run on the CPU")
		}
	}
	if r.OS == "darwin" && r.Arch == "arm64" {
		for _, g := range r.GPUs {
			if g.Vendor == VendorApple {
				r.Backend = BackendMetal
				r.VRAMTotalBytes, r.VRAMFreeBytes = g.VRAMTotalBytes, g.VRAMFreeBytes
				return
			}
		}
	}
}

// driverOK reports whether a vendor's GPUs were seen by its own tool (which
// shows the driver works), not only in sysfs.
func (r *Report) driverOK(vendor string) bool {
	for _, g := range r.GPUs {
		if g.Vendor == vendor && g.Driver != "" {
			return true
		}
	}
	return false
}

func hasVendor(gs []GPU, vendor string) bool {
	return slices.ContainsFunc(gs, func(g GPU) bool { return g.Vendor == vendor })
}
