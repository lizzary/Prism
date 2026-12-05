package models

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"sort"

	"prism/internal/engine"
)

type Tag struct {
	Name       string  `json:"name"`
	Confidence float32 `json:"confidence"`
}
type Result struct {
	Tags   []Tag
	Vector []float32
}

type Driver struct {
	profile                 driverProfile
	vision, text            *engine.Session
	imageOutput, textOutput int
	imageInput              int
	emptyImage              engine.Tensor
	batch                   int
	tokens                  *gemmaTokenizer
	canonicalize            bool
}

func selectOutput(ports []engine.Port, width int, names ...string) (int, error) {
	// Prefer the named pooled/probability output. A graph with several heads
	// of the same width (e.g. AnimeTIMM) cannot be selected by size alone.
	for _, name := range names {
		for i, port := range ports {
			if port.Name == name && port.Type == "float32" && len(port.Shape) == 2 && (port.Shape[1] < 0 || port.Shape[1] == int64(width)) {
				return i, nil
			}
		}
	}
	if len(ports) == 1 {
		p := ports[0]
		if p.Type == "float32" && len(p.Shape) == 2 && (p.Shape[1] < 0 || p.Shape[1] == int64(width)) {
			return 0, nil
		}
	}
	return 0, fmt.Errorf("expected a float32 output of width %d, got %v", width, ports)
}

func OpenDriver(spec Spec, modelDir, dependenceDir string, gpu bool, parallelism int) (_ *Driver, err error) {
	p, err := profileFor(spec, modelDir)
	if err != nil {
		return nil, err
	}
	d := &Driver{profile: p, canonicalize: spec.ID == "siglip2-large"}
	defer func() {
		if err != nil {
			_ = d.Close()
		}
	}()
	d.vision, err = engine.OpenONNX(dependenceDir, filepath.Join(modelDir, p.vision), gpu, parallelism, p.disabledOptimizers...)
	if err != nil {
		return nil, err
	}
	shared := p.vision == p.text
	if shared {
		if len(d.vision.Inputs) != 2 {
			return nil, fmt.Errorf("expected image and text inputs, got %v", d.vision.Inputs)
		}
		if d.vision.Inputs[0].Name != "pixel_values" {
			d.imageInput = 1
		}
		ids := d.vision.Inputs[1-d.imageInput]
		if d.vision.Inputs[d.imageInput].Name != "pixel_values" || ids.Name != "input_ids" || ids.Type != "int64" || len(ids.Shape) != 2 || ids.Shape[1] >= 0 {
			return nil, fmt.Errorf("expected pixel_values and variable-length int64 input_ids, got %v", d.vision.Inputs)
		}
		d.emptyImage = engine.Tensor{Float32: make([]float32, 3*p.size*p.size), Shape: p.imageShape(1)}
	} else if len(d.vision.Inputs) != 1 {
		return nil, fmt.Errorf("expected one image input, got %v", d.vision.Inputs)
	}
	input := d.vision.Inputs[d.imageInput]
	shape := p.imageShape(1)
	if input.Type != "float32" || len(input.Shape) != 4 {
		return nil, fmt.Errorf("unexpected image input %v", input)
	}
	for i := 1; i < 4; i++ {
		if input.Shape[i] >= 0 && input.Shape[i] != shape[i] {
			return nil, fmt.Errorf("unexpected image dimensions %v", input.Shape)
		}
	}
	d.batch = 8
	if input.Shape[0] >= 0 {
		if input.Shape[0] != 1 {
			return nil, fmt.Errorf("unsupported fixed batch size %d", input.Shape[0])
		}
		d.batch = 1
	}
	if p.dimension == 0 {
		d.imageOutput, err = selectOutput(d.vision.Outputs, len(p.labels), "prediction", "probs", "logits")
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	d.imageOutput, err = selectOutput(d.vision.Outputs, p.dimension, "image_embeds", "embedding", "pooler_output")
	if err != nil {
		return nil, err
	}
	d.tokens, err = loadGemma(filepath.Join(modelDir, p.tokenizer))
	if err != nil {
		return nil, err
	}
	if shared {
		d.text = d.vision
	} else {
		d.text, err = engine.OpenONNX(dependenceDir, filepath.Join(modelDir, p.text), gpu, parallelism)
		if err != nil {
			return nil, err
		}
	}
	seenIDs := false
	for i, port := range d.text.Inputs {
		if shared && i == d.imageInput {
			continue
		}
		if port.Name != "text" && port.Name != "input_ids" && port.Name != "attention_mask" {
			return nil, fmt.Errorf("unexpected text input %v", port)
		}
		if (port.Type != "int32" && port.Type != "int64") || len(port.Shape) != 2 || (port.Shape[0] >= 0 && port.Shape[0] != 1) || (port.Shape[1] >= 0 && port.Shape[1] != 64) {
			return nil, fmt.Errorf("unexpected text input %v", port)
		}
		if port.Name != "attention_mask" {
			seenIDs = true
		}
	}
	if !seenIDs {
		return nil, errors.New("text graph is missing token ID input")
	}
	d.textOutput, err = selectOutput(d.text.Outputs, p.dimension, "text_embeds", "embedding", "pooler_output")
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (p driverProfile) imageShape(batch int) []int64 {
	s := int64(p.size)
	if p.nhwc {
		return []int64{int64(batch), s, s, 3}
	}
	return []int64{int64(batch), 3, s, s}
}

func (d *Driver) BatchSize() int                             { return d.batch }
func (d *Driver) Prepare(img image.Image) ([]float32, error) { return d.profile.prepare(img) }

func (d *Driver) Images(ctx context.Context, pixels [][]float32) ([]Result, error) {
	n := len(pixels)
	if n < 1 || n > d.batch {
		return nil, fmt.Errorf("invalid batch size %d (maximum %d)", n, d.batch)
	}
	width := 3 * d.profile.size * d.profile.size
	for _, row := range pixels {
		if len(row) != width {
			return nil, fmt.Errorf("invalid image tensor length %d", len(row))
		}
	}
	data := pixels[0]
	if n > 1 {
		data = make([]float32, 0, n*width)
		for _, row := range pixels {
			data = append(data, row...)
		}
	}
	imageTensor := engine.Tensor{Float32: data, Shape: d.profile.imageShape(n)}
	inputs := []engine.Tensor{imageTensor}
	if d.vision == d.text {
		// The joint export has independent batch axes and a dynamic text length.
		// One EOS token satisfies its unused text branch for the whole image batch.
		inputs = make([]engine.Tensor, 2)
		inputs[1-d.imageInput] = engine.Tensor{Int64: []int64{int64(d.tokens.eos)}, Shape: []int64{1, 1}}
		inputs[d.imageInput] = imageTensor
	}
	output, err := d.vision.Run(ctx, inputs)
	if err != nil {
		return nil, err
	}
	tensor := output[d.imageOutput]
	channels := max(d.profile.dimension, len(d.profile.labels))
	if len(tensor.Shape) != 2 || tensor.Shape[0] != int64(n) || tensor.Shape[1] != int64(channels) || len(tensor.Float32) != n*channels {
		return nil, fmt.Errorf("unexpected image output %v", tensor.Shape)
	}
	result := make([]Result, n)
	for i := range result {
		row := tensor.Float32[i*channels : (i+1)*channels]
		if d.profile.dimension > 0 {
			result[i].Vector, err = normalize(row)
		} else {
			result[i].Tags, err = d.profile.tags(row)
		}
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (p driverProfile) tags(row []float32) ([]Tag, error) {
	tags := []Tag{}
	for i, x := range row {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return nil, errors.New("non-finite tag score")
		}
		if p.logits {
			x = float32(1 / (1 + math.Exp(-float64(x))))
		}
		if x < 0 || x > 1 {
			return nil, errors.New("tag probability outside [0,1]")
		}
		threshold := p.labels[i].threshold
		if x > threshold || (p.inclusiveThreshold && x == threshold) {
			tags = append(tags, Tag{p.labels[i].name, x})
		}
	}
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Confidence > tags[j].Confidence })
	return tags[:min(64, len(tags))], nil
}

func normalize(vec []float32) ([]float32, error) {
	var sum float64
	for _, v := range vec {
		sum += float64(v) * float64(v)
	}
	if sum == 0 || math.IsInf(sum, 0) || math.IsNaN(sum) {
		return nil, errors.New("invalid embedding norm")
	}
	scale := 1 / math.Sqrt(sum)
	out := make([]float32, len(vec))
	for i, v := range vec {
		out[i] = float32(float64(v) * scale)
	}
	return out, nil
}

func (d *Driver) textInputs(text string) []engine.Tensor {
	ids, mask := d.tokens.encode(text, d.canonicalize)
	input := make([]engine.Tensor, len(d.text.Inputs))
	for i, port := range d.text.Inputs {
		if port.Name == "pixel_values" {
			input[i] = d.emptyImage
			continue
		}
		values := ids
		if port.Name == "attention_mask" {
			values = mask
		}
		input[i].Shape = []int64{1, 64}
		if port.Type == "int64" {
			input[i].Int64 = values[:]
		} else {
			input[i].Int32 = make([]int32, len(values))
			for j, id := range values {
				input[i].Int32[j] = int32(id)
			}
		}
	}
	return input
}

func (d *Driver) Text(ctx context.Context, text string) ([]float32, error) {
	if d.text == nil {
		return nil, errors.New("this model has no text tower")
	}
	output, err := d.text.Run(ctx, d.textInputs(text))
	if err != nil {
		return nil, err
	}
	t := output[d.textOutput]
	if len(t.Shape) != 2 || t.Shape[0] != 1 || t.Shape[1] != int64(d.profile.dimension) || len(t.Float32) != d.profile.dimension {
		return nil, fmt.Errorf("unexpected text output shape %v", t.Shape)
	}
	return normalize(t.Float32)
}

func (d *Driver) Close() error {
	var vision, text error
	if d.text == d.vision {
		d.text = nil
	}
	if d.vision != nil {
		vision = d.vision.Close()
		d.vision = nil
	}
	if d.text != nil {
		text = d.text.Close()
		d.text = nil
	}
	d.tokens = nil
	return errors.Join(vision, text)
}
