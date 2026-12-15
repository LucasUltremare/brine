package localai

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// ggufInfo is what the fit estimate needs from a GGUF file's metadata.
type ggufInfo struct {
	Arch          string
	Layers        int
	ContextMax    int
	Embedding     int
	Heads         int
	KVHeads       []int // one value, or one per layer
	KeyLen        int
	ValueLen      int
	Experts       int
	ExpertsUsed   int
	SlidingWindow int
}

// KVBytesPerToken is the f16 key/value cache one token of context takes, or 0
// when the metadata does not say enough.
func (g ggufInfo) KVBytesPerToken() int64 {
	k, v := g.KeyLen, g.ValueLen
	if k == 0 && g.Heads > 0 {
		k = g.Embedding / g.Heads
	}
	if v == 0 {
		v = k
	}
	if g.Layers <= 0 || k <= 0 || len(g.KVHeads) == 0 {
		return 0
	}
	var heads int64
	for i := range g.Layers {
		h := g.KVHeads[0]
		if len(g.KVHeads) == g.Layers {
			h = g.KVHeads[i]
		}
		heads += int64(h)
	}
	return heads * int64(k+v) * 2
}

// GGUF value types.
const (
	gU8 = iota
	gI8
	gU16
	gI16
	gU32
	gI32
	gF32
	gBool
	gString
	gArray
	gU64
	gI64
	gF64
)

const (
	maxGGUFString = 1 << 20
	maxGGUFArray  = 1 << 24
)

var errGGUF = errors.New("not a readable GGUF file")

// readGGUF reads the metadata at the start of a GGUF file. It stops as soon
// as it has what it needs, so only the first part of a large file is read.
func readGGUF(r io.Reader) (ggufInfo, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var hdr struct {
		Magic   [4]byte
		Version uint32
		Tensors uint64
		KVs     uint64
	}
	if err := binary.Read(br, binary.LittleEndian, &hdr); err != nil || string(hdr.Magic[:]) != "GGUF" {
		return ggufInfo{}, errGGUF
	}
	if hdr.Version < 2 || hdr.KVs > 1<<20 {
		return ggufInfo{}, fmt.Errorf("%w: version %d", errGGUF, hdr.Version)
	}
	d := ggufDecoder{r: br}
	// Keys come in any order (often sorted, so general.architecture is
	// after the model's own): keep the numbers, read them at the end.
	nums := map[string]int{}
	arrays := map[string][]int{}
	var g ggufInfo
	for range hdr.KVs {
		key := d.str()
		typ := d.u32()
		if d.err != nil {
			break
		}
		if strings.HasPrefix(key, "tokenizer.") && g.Arch != "" && nums[g.Arch+".block_count"] > 0 {
			break // what is left is the tokenizer's vocabulary
		}
		if typ == gArray {
			// Only per-layer head counts matter; the vocabulary is skipped.
			if vals := d.array(strings.HasSuffix(key, ".attention.head_count_kv")); len(vals) > 0 {
				arrays[key] = vals
			}
			continue
		}
		n, isNum := d.value(typ)
		if key == "general.architecture" {
			g.Arch = d.last
		}
		if isNum {
			nums[key] = n
		}
	}
	if g.Arch == "" {
		return g, fmt.Errorf("%w: no architecture", errGGUF)
	}
	k := func(s string) int { return nums[g.Arch+"."+s] }
	g.Layers, g.ContextMax, g.Embedding, g.Heads = k("block_count"), k("context_length"), k("embedding_length"), k("attention.head_count")
	g.KeyLen, g.ValueLen, g.SlidingWindow = k("attention.key_length"), k("attention.value_length"), k("attention.sliding_window")
	g.Experts, g.ExpertsUsed = k("expert_count"), k("expert_used_count")
	if v, ok := arrays[g.Arch+".attention.head_count_kv"]; ok {
		g.KVHeads = v
	} else if n := k("attention.head_count_kv"); n > 0 {
		g.KVHeads = []int{n}
	} else if g.Heads > 0 {
		g.KVHeads = []int{g.Heads}
	}
	if g.Layers == 0 {
		return g, fmt.Errorf("%w: no layer count", errGGUF)
	}
	return g, nil
}

type ggufDecoder struct {
	r    *bufio.Reader
	err  error
	last string // the last string value read
}

func (d *ggufDecoder) read(n int) []byte {
	if d.err != nil {
		return nil
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(d.r, b); err != nil {
		d.err = err
		return nil
	}
	return b
}

func (d *ggufDecoder) skip(n uint64) {
	if d.err == nil {
		if _, err := d.r.Discard(int(n)); err != nil {
			d.err = err
		}
	}
}

func (d *ggufDecoder) u32() uint32 {
	if b := d.read(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (d *ggufDecoder) u64() uint64 {
	if b := d.read(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (d *ggufDecoder) str() string {
	n := d.u64()
	if n > maxGGUFString {
		d.err = errors.New("string too long")
		return ""
	}
	return string(d.read(int(n)))
}

var ggufSize = map[uint32]int{gU8: 1, gI8: 1, gBool: 1, gU16: 2, gI16: 2, gU32: 4, gI32: 4, gF32: 4, gU64: 8, gI64: 8, gF64: 8}

// value reads one scalar; integers come back as int.
func (d *ggufDecoder) value(typ uint32) (int, bool) {
	if typ == gString {
		d.last = d.str()
		return 0, false
	}
	size, ok := ggufSize[typ]
	if !ok {
		d.err = fmt.Errorf("unknown value type %d", typ)
		return 0, false
	}
	b := d.read(size)
	if b == nil {
		return 0, false
	}
	switch typ {
	case gU8, gI8, gBool:
		return int(b[0]), typ != gBool
	case gU16, gI16:
		return int(binary.LittleEndian.Uint16(b)), true
	case gU32:
		return int(binary.LittleEndian.Uint32(b)), true
	case gI32:
		return int(int32(binary.LittleEndian.Uint32(b))), true
	case gU64, gI64:
		v := binary.LittleEndian.Uint64(b)
		if v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	}
	return 0, false // floats are not needed
}

// array reads an array, keeping integer values only when keep is set.
func (d *ggufDecoder) array(keep bool) []int {
	typ := d.u32()
	n := d.u64()
	if d.err != nil || n > maxGGUFArray {
		if d.err == nil {
			d.err = errors.New("array too long")
		}
		return nil
	}
	if typ == gString {
		for range n {
			d.skip(d.u64())
		}
		return nil
	}
	if typ == gArray {
		d.err = errors.New("nested arrays")
		return nil
	}
	size, ok := ggufSize[typ]
	if !ok {
		d.err = fmt.Errorf("unknown array type %d", typ)
		return nil
	}
	if !keep {
		d.skip(n * uint64(size))
		return nil
	}
	out := make([]int, 0, n)
	for range n {
		v, _ := d.value(typ)
		out = append(out, v)
	}
	return out
}
