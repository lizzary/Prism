package media

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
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
	Class  string                    `json:"class_type"`
	Inputs map[string]jsontext.Value `json:"inputs"`
}
type graph map[string]graphNode

func literal(v jsontext.Value) string {
	switch v.Kind() {
	case '"':
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
	case '0':
		return string(v)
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
		var link []jsontext.Value
		if json.Unmarshal(next, &link) != nil || len(link) != 2 {
			continue
		}
		id := literal(link[0])
		if seen[id] {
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
	var g graph
	if json.Unmarshal(data, &g) != nil {
		return nil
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
			if x, err := strconv.ParseFloat(literal(input[k]), 64); err == nil {
				*dst = &x
			}
		}
		score := 0
		for _, ok := range []bool{c.Model != "", c.Positive != "", c.Negative != "", c.Seed != "", c.Sampler != "", c.Scheduler != "", c.Steps != nil, c.CFG != nil} {
			if ok {
				score++
			}
		}
		if score == 8 {
			return &c
		}
		if score > high {
			best = &c
			high = score
		}
	}
	return best
}

// Workflow returns the bounded workflow and prompt JSON embedded in a PNG.
func Workflow(src io.ReaderAt, size int64) map[string]jsontext.Value {
	out := map[string]jsontext.Value{}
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
				if val := jsontext.Value(pngJSON(kind, data, key)); val.IsValid() {
					out[key] = val
				}
			}
		}
		off += 12 + n
	}
	return out
}
