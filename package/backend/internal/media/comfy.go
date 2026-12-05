package media

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json/jsontext"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

type Comfy struct {
	Model, Seed, Positive, Negative, Sampler, Scheduler string
	Steps                                               *int
	CFG, Denoise                                        *float64
}

const maxMetadata = 8 << 20

// readPNGMetadata skips pixel data by offset, including metadata after IDAT.
func readPNGMetadata(src io.ReaderAt, size int64, workflow bool) (prompt *Comfy, exif []byte, alpha bool) {
	var header [8]byte
	for offset := int64(8); offset+12 <= size; {
		if _, err := src.ReadAt(header[:], offset); err != nil {
			break
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		if length > size-offset-12 {
			break
		}
		kind := string(header[4:])
		switch kind {
		case "tRNS":
			alpha = true
		case "IHDR":
			var color [1]byte
			if length == 13 {
				_, _ = src.ReadAt(color[:], offset+17)
				alpha = color[0] == 4 || color[0] == 6
			}
		case "eXIf", "tEXt", "zTXt", "iTXt":
			if length <= maxMetadata && ((kind == "eXIf") != workflow) {
				data := make([]byte, length)
				if _, err := src.ReadAt(data, offset+8); err != nil {
					return
				}
				if kind == "eXIf" {
					exif = data
				} else if prompt == nil {
					prompt = pngPrompt(kind, data)
				}
			}
		case "IEND":
			return
		}
		offset += 12 + length
	}
	return
}

func pngPrompt(kind string, data []byte) *Comfy {
	value := pngJSON(kind, data, "prompt")
	if value == nil {
		return nil
	}
	return parsePrompt(value)
}

func pngJSON(kind string, data []byte, want string) []byte {
	key, data, ok := bytes.Cut(data, []byte{0})
	if !ok || string(key) != want {
		return nil
	}
	compressed := false
	switch kind {
	case "zTXt":
		if len(data) == 0 || data[0] != 0 {
			return nil
		}
		data = data[1:]
		compressed = true
	case "iTXt":
		if len(data) < 2 || data[0] > 1 || data[1] != 0 {
			return nil
		}
		compressed = data[0] == 1
		data = data[2:]
		for range 2 {
			_, data, ok = bytes.Cut(data, []byte{0})
			if !ok {
				return nil
			}
		}
	}
	if compressed {
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		defer zr.Close()
		data, err = io.ReadAll(io.LimitReader(zr, maxMetadata+1))
		if err != nil || len(data) > maxMetadata {
			return nil
		}
	}
	return data
}

type graphNode struct {
	Class  string
	Inputs map[string]jsontext.Value
}
type graph map[string]graphNode

func literal(v jsontext.Value) string {
	switch v.Kind() {
	case '"':
		if len(v) < 2 || v[len(v)-1] != '"' {
			return ""
		}
		if bytes.IndexByte(v, '\\') >= 0 {
			if decoded, err := jsontext.AppendUnquote(nil, v); err == nil {
				return string(decoded)
			}
		}
		// Keep readable prompt text even when an exporter leaves a line
		// break or an unrecognized escape in a quoted string.
		return strings.ToValidUTF8(string(v[1:len(v)-1]), "\uFFFD")
	case '0':
		return strings.ToValidUTF8(string(v), "\uFFFD")
	}
	return ""
}

func (g graph) resolve(input jsontext.Value, keys []string, edges []string) string {
	// Breadth-first walk prefers the nearest upstream encoder/loader and
	// terminates on cycles. Only trace inputs with the requested semantics.
	queue := []jsontext.Value{input}
	seen := map[string]bool{}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if next.Kind() != '[' {
			continue
		}
		// The first item identifies the upstream node. The output slot is
		// irrelevant when looking up the node's named inputs.
		link := bytes.TrimSpace(next[1:])
		id := literal(link[:promptValueLen(link)])
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		node, ok := g[id]
		if !ok {
			continue
		}
		for _, key := range keys {
			if value := literal(node.Inputs[key]); value != "" {
				return value
			}
		}
		for _, key := range edges {
			if v := node.Inputs[key]; v.Kind() == '[' {
				queue = append(queue, v)
			}
		}
	}
	return ""
}

func parsePrompt(data []byte) *Comfy {
	g := graph{}
	for id, raw := range promptMembers(data) {
		var node graphNode
		for key, value := range promptMembers(raw) {
			switch key {
			case "class_type":
				node.Class = literal(value)
			case "inputs":
				node.Inputs = map[string]jsontext.Value{}
				for name, input := range promptMembers(value) {
					node.Inputs[name] = input
				}
			}
		}
		if len(node.Inputs) > 0 {
			g[id] = node
		}
	}
	ids := []string{}
	for id, node := range g {
		if strings.Contains(strings.ToLower(node.Class), "ksampler") {
			ids = append(ids, id)
		}
	}
	// ComfyUI assigns increasing integer IDs. Break ties deterministically for
	// graphs with arbitrary string IDs.
	sort.Slice(ids, func(i, j int) bool {
		a, e1 := strconv.ParseUint(ids[i], 10, 64)
		b, e2 := strconv.ParseUint(ids[j], 10, 64)
		if (e1 == nil) != (e2 == nil) {
			return e1 == nil
		}
		if e1 == nil && a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	var best *Comfy
	high := 0
	for _, id := range ids {
		input := g[id].Inputs
		textKeys := []string{"text", "text_g", "text_l"}
		c := Comfy{Model: g.resolve(input["model"], []string{"ckpt_name", "unet_name", "model_name"}, []string{"model", "unet"}),
			Positive: g.resolve(input["positive"], textKeys, []string{"positive", "conditioning", "conditioning_to", "conditioning_1"}),
			Negative: g.resolve(input["negative"], textKeys, []string{"negative", "conditioning", "conditioning_to", "conditioning_1"}),
			Seed:     literal(input["seed"]), Sampler: literal(input["sampler_name"]), Scheduler: literal(input["scheduler"])}
		if c.Seed == "" {
			c.Seed = literal(input["noise_seed"])
		}
		if x, err := strconv.Atoi(literal(input["steps"])); err == nil {
			c.Steps = &x
		}
		for k, dst := range map[string]**float64{"cfg": &c.CFG, "denoise": &c.Denoise} {
			if x, err := strconv.ParseFloat(literal(input[k]), 64); err == nil && !math.IsNaN(x) && !math.IsInf(x, 0) {
				*dst = &x
			}
		}
		score := 0
		fields := [...]bool{c.Model != "", c.Positive != "", c.Negative != "", c.Seed != "", c.Sampler != "", c.Scheduler != "", c.Steps != nil, c.CFG != nil, c.Denoise != nil}
		for _, ok := range fields {
			if ok {
				score++
			}
		}
		if score == len(fields) {
			return &c
		}
		if score > high {
			best = &c
			high = score
		}
	}
	return best
}

// Workflow returns the embedded documents as JSON values when possible and
// as their original text when the metadata uses non-standard JSON.
func Workflow(src io.ReaderAt, size int64) map[string]any {
	out := map[string]any{}
	var header [8]byte
	if _, err := src.ReadAt(header[:], 0); err != nil || string(header[:]) != "\x89PNG\r\n\x1a\n" {
		return out
	}
	for off := int64(8); off+12 <= size; {
		if _, err := src.ReadAt(header[:], off); err != nil {
			break
		}
		n := int64(binary.BigEndian.Uint32(header[:4]))
		if n > size-off-12 {
			break
		}
		kind := string(header[4:])
		if kind == "IEND" {
			break
		}
		if n <= maxMetadata && (kind == "zTXt" || kind == "iTXt" || kind == "tEXt") {
			data := make([]byte, n)
			if _, err := src.ReadAt(data, off+8); err != nil {
				break
			}
			for _, key := range []string{"workflow", "prompt"} {
				val := jsontext.Value(pngJSON(kind, data, key))
				if val == nil {
					continue
				}
				if val.IsValid() {
					out[key] = val
				} else {
					out[key] = strings.ToValidUTF8(string(val), "\uFFFD")
				}
			}
		}
		off += 12 + n
	}
	return out
}
