package models

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

type label struct {
	name      string
	threshold float32
}
type driverProfile struct {
	vision, text, tokenizer string
	disabledOptimizers      []string
	size, dimension         int
	mean, std               [3]float32
	resize, filter          string
	fill, background        color.NRGBA
	bgr, nhwc, logits       bool
	inclusiveThreshold      bool
	labels                  []label
}

func profileFor(spec Spec, dir string) (driverProfile, error) {
	p := driverProfile{resize: "squash", filter: "bilinear", background: color.NRGBA{A: 255}}
	switch spec.ID {
	case "ram-plus", "ram-plus-int8":
		p.vision = "ram_plus.onnx"
		if spec.ID == "ram-plus-int8" {
			p.vision = "ram_plus_int8.onnx"
		}
		p.size, p.logits = 384, true
		p.mean = [3]float32{0.485, 0.456, 0.406}
		p.std = [3]float32{0.229, 0.224, 0.225}
		names, err := os.ReadFile(filepath.Join(dir, "ram_tag_list.txt"))
		if err != nil {
			return p, err
		}
		thresholds, err := os.ReadFile(filepath.Join(dir, "ram_tag_list_threshold.txt"))
		if err != nil {
			return p, err
		}
		rows := strings.Split(strings.TrimSpace(string(names)), "\n")
		values := strings.Fields(string(thresholds))
		if len(rows) != 4585 || len(values) != len(rows) {
			return p, errors.New("RAM++ label and threshold tables must contain 4585 entries")
		}
		for i, name := range rows {
			value, err := strconv.ParseFloat(values[i], 32)
			if err != nil || !(value >= 0 && value <= 1) || strings.TrimSpace(name) == "" {
				return p, fmt.Errorf("invalid RAM++ label or threshold at row %d", i+1)
			}
			p.labels = append(p.labels, label{strings.TrimSpace(name), float32(value)})
		}
	case "siglip2-base-16-224", "siglip2-base", "siglip2-large":
		p.mean, p.std = [3]float32{0.5, 0.5, 0.5}, [3]float32{0.5, 0.5, 0.5}
		embedding, _ := spec.Embedding()
		p.size, p.dimension = 256, embedding.Dimension
		p.vision, p.text, p.tokenizer = "visual/model.onnx", "textual/model.onnx", "textual/tokenizer.json"
		p.filter = "bicubic"
		switch spec.ID {
		case "siglip2-base-16-224":
			p.size = 224
			p.vision, p.text, p.tokenizer = "onnx/model_fp16.onnx", "onnx/model_fp16.onnx", "tokenizer.json"
			p.filter = "bilinear"
			// ORT 1.26's fusion leaves a dangling cast in this FP16 export.
			p.disabledOptimizers = []string{"SimplifiedLayerNormFusion"}
		case "siglip2-base":
			p.vision, p.text, p.tokenizer = "onnx/vision_model.onnx", "onnx/text_model.onnx", "tokenizer.json"
			p.filter = "bilinear"
		}
	case "pixai-tagger-v1", "animetimm-convformer-s36":
		return gatedProfile(spec, dir)
	default:
		return p, fmt.Errorf("unsupported model %q", spec.ID)
	}
	return p, nil
}

var lanczos = &draw.Kernel{Support: 3, At: func(x float64) float64 {
	if x == 0 {
		return 1
	}
	a := math.Pi * x
	return 3 * math.Sin(a) * math.Sin(a/3) / (a * a)
}}

func (p driverProfile) prepare(src image.Image) ([]float32, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("empty input image")
	}
	size := p.size
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	dstRect, srcRect := dst.Bounds(), src.Bounds()
	w, h := srcRect.Dx(), srcRect.Dy()
	switch p.resize {
	case "pad":
		factor := float64(size) / float64(max(w, h))
		rw, rh := max(1, int(float64(w)*factor)), max(1, int(float64(h)*factor))
		dstRect = image.Rect(0, 0, rw, rh).Add(image.Pt((size-rw)/2, (size-rh)/2))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(p.fill), image.Point{}, draw.Src)
	case "crop":
		side := min(w, h)
		origin := srcRect.Min.Add(image.Pt((w-side)/2, (h-side)/2))
		srcRect = image.Rectangle{Min: origin, Max: origin.Add(image.Pt(side, side))}
	}
	scaler := draw.Scaler(draw.BiLinear)
	switch p.filter {
	case "bicubic":
		scaler = draw.CatmullRom
	case "lanczos":
		scaler = lanczos
	}
	draw.Draw(dst, dstRect, image.NewUniform(p.background), image.Point{}, draw.Src)
	scaler.Scale(dst, dstRect, src, srcRect, draw.Over, nil)
	area := size * size
	out := make([]float32, area*3)
	for i := 0; i < area; i++ {
		for c := range 3 {
			source := c
			if p.bgr {
				source = 2 - c
			}
			index := c*area + i
			if p.nhwc {
				index = 3*i + c
			}
			out[index] = (float32(dst.Pix[4*i+source])/255 - p.mean[c]) / p.std[c]
		}
	}
	return out, nil
}
