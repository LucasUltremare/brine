package localai

// The fit estimate: will a model run well on this computer? Pure logic over
// the model's Facts and the Machine, so it is easy to test and to explain.
//
// What a model needs is its weights, the key/value cache for the context
// (agents send long prompts, so DefaultContext tokens), and some working
// memory. Then:
//
//   - good: it all fits in the GPU's memory (on a Mac, the share of memory
//     macOS lets the GPU use), or, on a computer without a usable GPU, in
//     the free memory and it is small enough per token to answer at a
//     usable speed.
//   - tight: it fits only by spilling from the GPU into the computer's
//     memory, or without a GPU it is slow or needs nearly all memory free.
//   - no: it does not fit at all.

// DefaultContext is the context, in tokens, the estimate is for. Coding
// agents send long instructions; less than this rarely works for them.
const DefaultContext = 32768

// Backends, as the hardware detection names them.
const (
	BackendCUDA  = "cuda"
	BackendROCm  = "rocm"
	BackendMetal = "metal"
	BackendCPU   = "cpu"
)

// Verdicts.
const (
	FitGood    = "good"
	FitTight   = "tight"
	FitNo      = "no"
	FitUnknown = "unknown"
)

// Why a verdict was given, for the UI to put in words.
const (
	WhyGPU      = "gpu"       // fits in the GPU's memory
	WhySplit    = "split"     // part on the GPU, part in the computer's memory: slower
	WhyCPU      = "cpu"       // no usable GPU, small enough to run on the processor
	WhyCPUSlow  = "cpu_slow"  // no usable GPU, fits but slow
	WhyMemory   = "memory"    // needs nearly all of the free memory
	WhyTooBig   = "too_big"   // more than this computer has
	WhyNoFacts  = "no_facts"  // the model's size is not known
	WhyNoDetect = "no_detect" // the hardware is not known
)

const (
	gib = int64(1) << 30
	mib = int64(1) << 20
	// cpuFastBytes is about how many bytes of weights a processor can read
	// per token and still answer at a usable speed (around ten words a
	// second on recent memory).
	cpuFastBytes = 6 * gib
)

// Machine is what the estimate needs to know about this computer, in
// bytes. The hardware detection fills it; Budget completes it.
type Machine struct {
	Backend string `json:"backend"` // cuda, rocm, metal or cpu
	CPU     string `json:"cpu,omitempty"`
	Cores   int    `json:"cores,omitempty"`
	GPU     string `json:"gpu,omitempty"`
	// RAMTotal and RAMAvailable are the computer's memory.
	RAMTotal     int64 `json:"ram_total_bytes"`
	RAMAvailable int64 `json:"ram_available_bytes"`
	// VRAMTotal and VRAMFree are the GPU's memory. On Apple Silicon the
	// detection reports all of the (shared) memory here.
	VRAMTotal int64 `json:"vram_total_bytes"`
	VRAMFree  int64 `json:"vram_free_bytes"`
	// GPUBudget is how much a model may use on the GPU (see Budget).
	GPUBudget int64 `json:"gpu_budget_bytes"`
}

// Budget sets GPUBudget. A GPU keeps some memory for itself and the
// desktop. On a Mac the GPU shares the computer's memory and macOS lets it
// use only part of it: about two thirds up to 36 GB, three quarters above.
func (m Machine) Budget() Machine {
	switch m.Backend {
	case BackendMetal:
		total := m.VRAMTotal
		if total <= 0 {
			total = m.RAMTotal
		}
		if total > 36*gib {
			m.GPUBudget = total / 4 * 3
		} else {
			m.GPUBudget = total / 3 * 2
		}
	case BackendCUDA, BackendROCm:
		m.GPUBudget = max(0, m.VRAMTotal-max(512*mib, m.VRAMTotal/20))
	default:
		m.GPUBudget = 0
	}
	return m
}

// Fit is the estimate for one model.
type Fit struct {
	Verdict string `json:"verdict"`
	Why     string `json:"why"`
	// NeedBytes is the memory the model needs with Context tokens.
	NeedBytes int64 `json:"need_bytes"`
	Context   int   `json:"context"`
}

// Need is the memory a model takes with ctx tokens of context: weights,
// key/value cache and working memory.
func Need(f Facts, ctx int) (int64, int) {
	if f.ContextMax > 0 && ctx > f.ContextMax {
		ctx = f.ContextMax
	}
	kv := f.KVBytesPerToken * int64(ctx)
	if f.KVBytesPerToken == 0 {
		kv = f.SizeBytes / 8 // unknown shape: a rough share of the weights
	}
	return f.SizeBytes + kv + 512*mib + f.SizeBytes/20, ctx
}

// activeBytes is about how much of the weights each token reads: all of
// them, or for a mixture of experts the shared part plus the experts used.
func activeBytes(f Facts) int64 {
	if f.Experts <= 0 || f.ExpertsUsed <= 0 || f.ExpertsUsed >= f.Experts {
		return f.SizeBytes
	}
	return min(f.SizeBytes, f.SizeBytes*int64(f.ExpertsUsed)/int64(f.Experts)+f.SizeBytes/10)
}

// Estimate says how a model would run on m (Budget already applied) with
// ctx tokens of context. m == nil: the hardware is not known.
func Estimate(f Facts, m *Machine, ctx int) Fit {
	need, ctx := Need(f, ctx)
	fit := Fit{NeedBytes: need, Context: ctx, Verdict: FitUnknown}
	switch {
	case f.SizeBytes <= 0:
		fit.Why, fit.NeedBytes = WhyNoFacts, 0
		return fit
	case m == nil || m.RAMTotal <= 0:
		fit.Why = WhyNoDetect
		return fit
	}
	free := m.RAMAvailable
	if free <= 0 {
		free = m.RAMTotal * 7 / 10
	}
	switch m.Backend {
	case BackendMetal:
		// One memory for both: past the GPU's share it still runs, slower,
		// as long as the computer has the room.
		switch {
		case need <= m.GPUBudget && need <= free:
			fit.Verdict, fit.Why = FitGood, WhyGPU
		case need <= m.GPUBudget:
			fit.Verdict, fit.Why = FitTight, WhyMemory
		case need <= free && need <= m.RAMTotal*85/100:
			fit.Verdict, fit.Why = FitTight, WhySplit
		default:
			fit.Verdict, fit.Why = FitNo, WhyTooBig
		}
	case BackendCUDA, BackendROCm:
		switch {
		case need <= m.GPUBudget:
			fit.Verdict, fit.Why = FitGood, WhyGPU
		case need <= m.GPUBudget+free*8/10:
			fit.Verdict, fit.Why = FitTight, WhySplit
		default:
			fit.Verdict, fit.Why = FitNo, WhyTooBig
		}
	default:
		switch {
		case need <= free*8/10 && activeBytes(f) <= cpuFastBytes:
			fit.Verdict, fit.Why = FitGood, WhyCPU
		case need <= free*8/10:
			fit.Verdict, fit.Why = FitTight, WhyCPUSlow
		case need <= m.RAMTotal*9/10:
			fit.Verdict, fit.Why = FitTight, WhyMemory
		default:
			fit.Verdict, fit.Why = FitNo, WhyTooBig
		}
	}
	return fit
}
