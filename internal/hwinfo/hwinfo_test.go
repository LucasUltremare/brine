package hwinfo

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeSource answers from recorded files. A value starting with "@" names a
// fixture under testdata.
type fakeSource struct {
	t     *testing.T
	files map[string]string
	cmds  map[string]fakeCmd // "bin arg arg"
	runs  int
}

type fakeCmd struct {
	out string
	err error
}

func (f *fakeSource) load(v string) string {
	if name, ok := strings.CutPrefix(v, "@"); ok {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.t.Fatal(err)
		}
		return string(b)
	}
	return v
}

func (f *fakeSource) ReadFile(name string) ([]byte, error) {
	v, ok := f.files[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return []byte(f.load(v)), nil
}

func (f *fakeSource) Glob(pattern string) ([]string, error) {
	seen := map[string]bool{}
	for name := range f.files {
		// Match the pattern against the same number of path elements.
		parts := strings.Split(name, "/")
		n := len(strings.Split(pattern, "/"))
		if len(parts) < n {
			continue
		}
		prefix := strings.Join(parts[:n], "/")
		if ok, _ := path.Match(pattern, prefix); ok {
			seen[prefix] = true
		}
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func (f *fakeSource) Exists(name string) bool {
	if _, ok := f.files[name]; ok {
		return true
	}
	for k := range f.files {
		if strings.HasPrefix(k, name+"/") {
			return true
		}
	}
	return false
}

func (f *fakeSource) Run(_ context.Context, bin string, args ...string) ([]byte, error) {
	f.runs++
	c, ok := f.cmds[strings.Join(append([]string{bin}, args...), " ")]
	if !ok {
		return nil, ErrNotFound
	}
	return []byte(f.load(c.out)), c.err
}

const (
	nvidiaQuery = "nvidia-smi --query-gpu=name,memory.total,memory.free,driver_version --format=csv,noheader,nounits"
	rocmQuery   = "rocm-smi --showproductname --showmeminfo vram --json"
	gib         = 1 << 30
)

func linuxBase(t *testing.T) *fakeSource {
	return &fakeSource{t: t, files: map[string]string{
		"/proc/cpuinfo": "@cpuinfo_x86",
		"/proc/meminfo": "@meminfo",
	}, cmds: map[string]fakeCmd{}}
}

func TestLinuxNVIDIA(t *testing.T) {
	src := linuxBase(t)
	src.cmds[nvidiaQuery] = fakeCmd{out: "@nvidia-smi.csv"}
	// sysfs also lists both cards; nvidia-smi wins, so no duplicates.
	src.files["/sys/class/drm/card0/device/vendor"] = "0x10de\n"
	src.files["/sys/class/drm/card0-DP-1/status"] = "connected\n"
	src.files["/sys/class/drm/card1/device/vendor"] = "0x10de\n"
	r := Detect(context.Background(), src, "linux", "amd64")

	if r.CPU.Model != "AMD Ryzen 9 7950X 16-Core Processor" || r.CPU.Threads != 4 || r.CPU.Cores != 2 {
		t.Errorf("cpu: %+v", r.CPU)
	}
	if want := []string{"avx", "avx2", "avx512", "fma", "f16c"}; !slices.Equal(r.CPU.Flags, want) {
		t.Errorf("flags: %v, want %v", r.CPU.Flags, want)
	}
	if r.Memory.TotalBytes != 65536000*1024 || r.Memory.AvailableBytes != 40960000*1024 {
		t.Errorf("memory: %+v", r.Memory)
	}
	if len(r.GPUs) != 2 {
		t.Fatalf("gpus: %+v", r.GPUs)
	}
	g := r.GPUs[0]
	if g.Vendor != VendorNVIDIA || g.Name != "NVIDIA GeForce RTX 4090" || g.VRAMTotalBytes != 24564*mib || g.VRAMFreeBytes != 23899*mib || g.Driver != "550.54.14" {
		t.Errorf("gpu 0: %+v", g)
	}
	if r.GPUs[1].VRAMFreeBytes != 0 || r.GPUs[1].VRAMTotalBytes != 12282*mib {
		t.Errorf("[N/A] free should be unknown: %+v", r.GPUs[1])
	}
	if r.Backend != BackendCUDA || r.VRAMTotalBytes != (24564+12282)*mib || r.VRAMFreeBytes != 23899*mib {
		t.Errorf("backend %s total %d free %d", r.Backend, r.VRAMTotalBytes, r.VRAMFreeBytes)
	}
	if len(r.Warnings) != 0 || r.InContainer {
		t.Errorf("warnings: %v", r.Warnings)
	}
}

func TestLinuxNVIDIANoDriver(t *testing.T) {
	src := linuxBase(t)
	src.cmds[nvidiaQuery] = fakeCmd{out: "@nvidia-smi-nodriver.txt", err: errors.New("nvidia-smi failed (exit 9): NVIDIA-SMI has failed")}
	src.files["/sys/class/drm/card0/device/vendor"] = "0x10de"
	src.files["/sys/class/drm/card0/device/device"] = "0x2684"
	r := Detect(context.Background(), src, "linux", "amd64")
	if r.Backend != BackendCPU {
		t.Errorf("backend without a driver: %s", r.Backend)
	}
	if len(r.GPUs) != 1 || r.GPUs[0].Name != "NVIDIA GPU 0x2684" || r.GPUs[0].Driver != "" {
		t.Errorf("gpus: %+v", r.GPUs)
	}
	if len(r.Warnings) != 2 || !strings.Contains(r.Warnings[0], "nvidia-smi") {
		t.Errorf("warnings: %q", r.Warnings)
	}
}

func TestLinuxROCm(t *testing.T) {
	src := linuxBase(t)
	src.cmds[rocmQuery] = fakeCmd{out: "@rocm-smi.json"}
	src.files["/dev/kfd"] = ""
	src.files["/sys/class/drm/card0/device/vendor"] = "0x1002"
	src.files["/sys/class/drm/card2/device/vendor"] = "0x8086"
	r := Detect(context.Background(), src, "linux", "amd64")
	if len(r.GPUs) != 3 {
		t.Fatalf("gpus: %+v", r.GPUs)
	}
	a, b := r.GPUs[0], r.GPUs[1]
	if a.Name != "Navi31 [Radeon RX 7900 XTX]" || a.GFXArch != "gfx1100" || a.VRAMTotalBytes != 25753026560 || a.VRAMFreeBytes != 25753026560-1197187072 {
		t.Errorf("card0: %+v", a)
	}
	if b.Name != "Navi 21 [Radeon RX 6800/6800 XT / 6900 XT]" || b.GFXArch != "gfx1030" {
		t.Errorf("card1 (old key spelling): %+v", b)
	}
	if i := r.GPUs[2]; i.Vendor != VendorIntel || !i.Integrated {
		t.Errorf("intel: %+v", i)
	}
	if r.Backend != BackendROCm || r.VRAMTotalBytes != 25753026560+17163091968 {
		t.Errorf("backend %s total %d", r.Backend, r.VRAMTotalBytes)
	}
}

func TestLinuxAMDSysfsWithoutKFD(t *testing.T) {
	src := linuxBase(t)
	src.files["/sys/class/drm/card0/device/vendor"] = "0x1002"
	src.files["/sys/class/drm/card0/device/device"] = "0x744c"
	src.files["/sys/class/drm/card0/device/mem_info_vram_total"] = "25753026560"
	src.files["/sys/class/drm/card0/device/mem_info_vram_used"] = "753026560"
	r := Detect(context.Background(), src, "linux", "amd64")
	if len(r.GPUs) != 1 || r.GPUs[0].VRAMFreeBytes != 25000000000 || r.GPUs[0].Integrated {
		t.Fatalf("gpus: %+v", r.GPUs)
	}
	if r.Backend != BackendCPU || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "/dev/kfd") {
		t.Errorf("backend %s warnings %q", r.Backend, r.Warnings)
	}
	// With the kernel driver the sysfs numbers are enough.
	src.files["/dev/kfd"] = ""
	if r := Detect(context.Background(), src, "linux", "amd64"); r.Backend != BackendROCm || r.VRAMFreeBytes != 25000000000 {
		t.Errorf("with kfd: %s %d", r.Backend, r.VRAMFreeBytes)
	}
}

func TestLinuxARMAndOldKernel(t *testing.T) {
	src := &fakeSource{t: t, files: map[string]string{
		"/proc/cpuinfo":      "@cpuinfo_arm",
		"/proc/meminfo":      "@meminfo_old",
		"/run/.containerenv": "",
	}}
	r := Detect(context.Background(), src, "linux", "arm64")
	if r.CPU.Model != "Raspberry Pi 5 Model B Rev 1.0" || r.CPU.Threads != 2 || r.CPU.Cores != 2 || !slices.Equal(r.CPU.Flags, []string{"neon"}) {
		t.Errorf("cpu: %+v", r.CPU)
	}
	if r.Memory.AvailableBytes != (1000000+200000+3000000)*1024 {
		t.Errorf("available without MemAvailable: %d", r.Memory.AvailableBytes)
	}
	if !r.InContainer || len(r.Warnings) != 1 || r.Backend != BackendCPU {
		t.Errorf("container: %v %q", r.InContainer, r.Warnings)
	}
}

func TestLinuxNothingReadable(t *testing.T) {
	r := Detect(context.Background(), &fakeSource{t: t}, "linux", "amd64")
	if r.Backend != BackendCPU || len(r.Warnings) != 2 || r.GPUs == nil || r.CPU.Flags == nil {
		t.Errorf("report: %+v", r)
	}
}

func TestDarwinAppleSilicon(t *testing.T) {
	src := &fakeSource{t: t, cmds: map[string]fakeCmd{
		"sysctl " + strings.Join(darwinSysctls, " "): {out: "@sysctl_m2", err: errors.New("sysctl failed (exit 1): unknown oid 'machdep.cpu.features'")},
		"vm_stat": {out: "@vm_stat"},
	}}
	r := Detect(context.Background(), src, "darwin", "arm64")
	if r.CPU.Model != "Apple M2 Max" || r.CPU.Cores != 12 || !slices.Equal(r.CPU.Flags, []string{"neon"}) {
		t.Errorf("cpu: %+v", r.CPU)
	}
	free := uint64(61262+600000+38738) * 16384
	if r.Memory.TotalBytes != 32*gib || r.Memory.AvailableBytes != free {
		t.Errorf("memory: %+v", r.Memory)
	}
	if len(r.GPUs) != 1 || !r.GPUs[0].UnifiedMemory || r.GPUs[0].Vendor != VendorApple || r.GPUs[0].Name != "Apple M2 Max GPU" {
		t.Fatalf("gpus: %+v", r.GPUs)
	}
	if r.Backend != BackendMetal || r.VRAMTotalBytes != 32*gib || r.VRAMFreeBytes != free {
		t.Errorf("backend %s %d %d", r.Backend, r.VRAMTotalBytes, r.VRAMFreeBytes)
	}
	if len(r.Warnings) != 0 {
		t.Errorf("partial sysctl output should not warn: %q", r.Warnings)
	}
	// Under Rosetta: Apple Silicon, but this build cannot use Metal.
	r = Detect(context.Background(), src, "darwin", "amd64")
	if r.Backend != BackendCPU || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "Rosetta") {
		t.Errorf("rosetta: %s %q", r.Backend, r.Warnings)
	}
}

func TestDarwinIntel(t *testing.T) {
	src := &fakeSource{t: t, cmds: map[string]fakeCmd{
		"sysctl " + strings.Join(darwinSysctls, " "): {out: "@sysctl_intel"},
	}}
	r := Detect(context.Background(), src, "darwin", "amd64")
	if r.CPU.Cores != 8 || r.CPU.Threads != 16 || !slices.Equal(r.CPU.Flags, []string{"avx", "avx2", "fma", "f16c"}) {
		t.Errorf("cpu: %+v", r.CPU)
	}
	if r.Backend != BackendCPU || len(r.GPUs) != 0 || r.Memory.TotalBytes != 16*gib {
		t.Errorf("report: %+v", r)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "vm_stat") {
		t.Errorf("warnings: %q", r.Warnings)
	}
}

func TestUnsupportedOS(t *testing.T) {
	r := Detect(context.Background(), &fakeSource{t: t}, "windows", "amd64")
	if r.Backend != BackendCPU || len(r.Warnings) != 1 {
		t.Errorf("report: %+v", r)
	}
}

func TestDetectorCache(t *testing.T) {
	src := linuxBase(t)
	src.cmds[nvidiaQuery] = fakeCmd{out: "@nvidia-smi.csv"}
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	d := &Detector{Src: src, GOOS: "linux", GOARCH: "amd64", TTL: time.Minute, Now: func() time.Time { return now }}
	ctx := context.Background()

	r := d.Get(ctx, false)
	if src.runs != 2 || !r.DetectedAt.Equal(now) {
		t.Fatalf("first: runs %d at %v", src.runs, r.DetectedAt)
	}
	// A caller changing its copy does not change the cache.
	r.GPUs[0].Name = "changed"
	r.Warnings = append(r.Warnings, "x")
	now = now.Add(30 * time.Second)
	if r := d.Get(ctx, false); src.runs != 2 || r.GPUs[0].Name != "NVIDIA GeForce RTX 4090" || len(r.Warnings) != 0 {
		t.Fatalf("cached: runs %d %+v", src.runs, r)
	}
	// Forced refresh detects again, but not twice within a couple of seconds.
	if d.Get(ctx, true); src.runs != 4 {
		t.Fatalf("refresh: runs %d", src.runs)
	}
	now = now.Add(time.Second)
	if d.Get(ctx, true); src.runs != 4 {
		t.Fatalf("refresh burst: runs %d", src.runs)
	}
	// The TTL expires.
	now = now.Add(2 * time.Minute)
	if r := d.Get(ctx, false); src.runs != 6 || !r.DetectedAt.Equal(now) {
		t.Fatalf("expired: runs %d", src.runs)
	}
}

func TestParseVMStatBadHeader(t *testing.T) {
	if got := parseVMStat([]byte("Mach Virtual Memory Statistics: (page size of )\nPages free: 10.\n")); got != 10*4096 {
		t.Errorf("got %d", got)
	}
}

func TestOSSourceMissingProgram(t *testing.T) {
	_, err := OSSource{}.Run(context.Background(), "brine-no-such-program")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err: %v", err)
	}
}

// TestThisMachine only checks that detecting the real machine never panics
// and always picks a backend.
func TestThisMachine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r := New().Get(ctx, false)
	if r.Backend == "" || r.OS == "" {
		t.Errorf("report: %+v", r)
	}
}
