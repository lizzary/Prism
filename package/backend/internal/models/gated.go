package models

import (
	"encoding/csv"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// Source revisions and mirror instructions are listed in docs/开发与维护文档.md.
func gatedSpecs() []Spec {
	return []Spec{
		{ID: "pixai-tagger-v1", Kind: "tagging", Name: "PixAI Tagger v1.0", Files: []File{
			{Path: "model.onnx", Size: 982084976, SHA256: "b92931bb37dc464697be6e79c963d4cb456dc260936e936a040b0a79845df31c"},
			{Path: "config.json", Size: 693918, SHA256: "f8a19b38661c37dc5fd519f2137be70f6f897972021b4ebc17b7d35a0e27b9dd"},
		}},
		{ID: "animetimm-convformer-s36", Kind: "tagging", Name: "AnimeTIMM ConvFormer-S36", Files: []File{
			{Path: "model.onnx", Size: 254865174, SHA256: "1d68b63f1b4e7079ad3e280341cc9a9bb0ee3fdb2cf88fa539a24658626ec1b9"},
			{Path: "preprocess.json", Size: 2125, GitBlob: "c82f15cd6f90a41ed6c99a9fb8b02e382d1ed747"},
			{Path: "selected_tags.csv", Size: 3363250, GitBlob: "9b59a0573061f62d79fc7723b69043d686e6ee36"},
		}},
	}
}

func gatedProfile(spec Spec, dir string) (driverProfile, error) {
	p := driverProfile{vision: "model.onnx", resize: "pad", background: color.NRGBA{255, 255, 255, 255}}
	if spec.ID == "pixai-tagger-v1" {
		p.size, p.filter, p.fill = 1008, "bilinear", color.NRGBA{A: 255}
		p.mean, p.std = [3]float32{0.5, 0.5, 0.5}, [3]float32{0.5, 0.5, 0.5}
		labels, err := pixaiLabels(filepath.Join(dir, "config.json"))
		p.labels = labels
		return p, err
	}
	// The pinned test transform pads to 448 before an identity resize and
	// center crop. Read the normalization coefficients from the export.
	p.fill, p.filter, p.size = p.background, "bilinear", 448
	p.inclusiveThreshold = true
	data, err := os.ReadFile(filepath.Join(dir, "preprocess.json"))
	if err != nil {
		return p, err
	}
	var preprocess struct {
		Test []struct {
			Type string    `json:"type"`
			Mean []float32 `json:"mean"`
			Std  []float32 `json:"std"`
		} `json:"test"`
	}
	if err := json.Unmarshal(data, &preprocess); err != nil {
		return p, err
	}
	for _, t := range preprocess.Test {
		if t.Type == "normalize" && len(t.Mean) == 3 && len(t.Std) == 3 {
			copy(p.mean[:], t.Mean)
			copy(p.std[:], t.Std)
		}
	}
	if slices.Min(p.std[:]) <= 0 {
		return p, errors.New("AnimeTIMM test transform is missing RGB normalization")
	}
	p.labels, err = animeLabels(filepath.Join(dir, "selected_tags.csv"))
	return p, err
}

func pixaiLabels(path string) ([]label, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Tags       []string           `json:"tags"`
		Groups     [][]jsontext.Value `json:"tags_split"`
		Thresholds map[string]float32 `json:"category_best_threshold"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	labels := make([]label, 0, len(cfg.Tags))
	for _, group := range cfg.Groups {
		var category string
		var count int
		if len(group) != 2 || json.Unmarshal(group[0], &category) != nil || json.Unmarshal(group[1], &count) != nil {
			return nil, errors.New("invalid PixAI tags_split entry")
		}
		threshold, ok := cfg.Thresholds[category]
		if !ok || threshold < 0 || threshold > 1 || count < 1 || count > len(cfg.Tags)-len(labels) {
			return nil, fmt.Errorf("invalid PixAI tag count or threshold for %q", category)
		}
		for _, name := range cfg.Tags[len(labels) : len(labels)+count] {
			labels = append(labels, label{name: name, threshold: threshold})
		}
	}
	if len(labels) == 0 || len(labels) != len(cfg.Tags) {
		return nil, errors.New("PixAI tag count differs from category totals")
	}
	return labels, nil
}

func animeLabels(path string) ([]label, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return nil, err
	}
	nameCol, thresholdCol := slices.Index(header, "name"), slices.Index(header, "best_threshold")
	if nameCol < 0 || thresholdCol < 0 {
		return nil, errors.New("AnimeTIMM tag table requires name and best_threshold")
	}
	var labels []label
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		t, err := strconv.ParseFloat(row[thresholdCol], 32)
		if err != nil || math.IsNaN(t) || t < 0 || t > 1 || row[nameCol] == "" {
			return nil, fmt.Errorf("invalid AnimeTIMM tag or threshold at row %d", len(labels)+2)
		}
		labels = append(labels, label{name: row[nameCol], threshold: float32(t)})
	}
	if len(labels) == 0 {
		return nil, errors.New("empty AnimeTIMM tag table")
	}
	return labels, nil
}
