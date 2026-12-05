// Prism's public file manifests are pinned to the revisions in config.Default.
// The SigLIP Large graph references 147 external tensors relative to textual/.
package models

import (
	_ "embed"
	"encoding/json/v2"
)

//go:embed public_files.json
var publicFiles []byte

type File struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256,omitempty"`
	GitBlob string `json:"gitBlob,omitempty"`
}

type Spec struct {
	ID, Kind, Name string
	Files          []File
}

type EmbeddingSpec struct {
	Table                                 string
	Dimension                             int
	MinTextSimilarity, MinImageSimilarity float64
}

// Embedding describes the sqlite-vec table and retrieval thresholds even when
// the native session has been unloaded.
func (s Spec) Embedding() (EmbeddingSpec, bool) {
	e := EmbeddingSpec{Dimension: 768, MinTextSimilarity: 0.05, MinImageSimilarity: 0.50}
	switch s.ID {
	case "siglip2-base-16-224":
		e.Table = "vec_siglip2_base_16_224"
	case "siglip2-base":
		e.Table = "vec_siglip2_base"
	case "siglip2-large":
		e.Table = "vec_siglip2_large"
		e.Dimension = 1024
	default:
		return EmbeddingSpec{}, false
	}
	return e, true
}

// Similarity converts sqlite-vec's cosine distance to a score and tests the
// cutoff appropriate to a text query or a query image.
func (e EmbeddingSpec) Similarity(distance float64, imageQuery bool) (float64, bool) {
	minimum := e.MinTextSimilarity
	if imageQuery {
		minimum = e.MinImageSimilarity
	}
	score := min(1.0, max(-1.0, 1-distance))
	return score, score >= minimum
}

func (s Spec) Size() int64 {
	var n int64
	for _, f := range s.Files {
		n += f.Size
	}
	return n
}

func Catalog() []Spec {
	var files map[string][]File
	if err := json.Unmarshal(publicFiles, &files); err != nil {
		panic(err)
	}
	models := []Spec{
		{"ram-plus", "tagging", "RAM++", files["ram-plus"]},
		{"ram-plus-int8", "tagging", "RAM++ INT8", files["ram-plus-int8"]},
	}
	models = append(models, gatedSpecs()...)
	return append(models,
		Spec{"siglip2-base-16-224", "embedding", "SigLIP 2 Base/16-224 FP16", files["siglip2-base-16-224"]},
		Spec{"siglip2-base", "embedding", "SigLIP 2 Base", files["siglip2-base"]},
		Spec{"siglip2-large", "embedding", "SigLIP 2 Large", files["siglip2-large"]},
	)
}
