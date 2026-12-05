package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"prism/internal/indexing/vector"
	"prism/internal/models"
	"prism/internal/settings"
)

type Capability struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

func (s *Service) selection(ctx context.Context) (modelID string, gpu bool, cap Capability, err error) {
	release, err := s.session.Shared(ctx)
	if err != nil {
		return "", false, cap, err
	}
	defer release()
	return s.selectionLocked(ctx)
}

func (s *Service) selectionLocked(ctx context.Context) (modelID string, gpu bool, cap Capability, err error) {
	val, err := settings.Get(ctx, s.session)
	if err != nil {
		return "", false, cap, err
	}
	if s.models == nil || val.Models.Embedding == nil || !s.models.Ready(*val.Models.Embedding) {
		return "", false, Capability{Reason: "noModel"}, nil
	}
	modelID = *val.Models.Embedding
	spec, ok := (models.Spec{ID: modelID}).Embedding()
	if !ok {
		return "", false, cap, fmt.Errorf("unknown embedding model %q", modelID)
	}
	err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM embeddings e JOIN `+spec.Table+` v ON v.rowid=e.rowid WHERE model_id=? AND EXISTS
            (SELECT 1 FROM files f WHERE f.content_hash=e.content_hash))`, modelID).Scan(&cap.Available)
	})
	if !cap.Available {
		cap.Reason = "noIndex"
	}
	return modelID, val.GPU, cap, err
}

func (s *Service) Capabilities(ctx context.Context) (map[string]Capability, error) {
	_, _, cap, err := s.selection(ctx)
	return map[string]Capability{"semantic": cap, "similar": cap}, err
}

type vectorQuery struct {
	model, file   string
	text, picture []byte
}

func (s *Service) prepareVectors(ctx context.Context, in Input, hasTerms bool, gateHeld bool) (v vectorQuery, err error) {
	semantic := hasTerms && in.Domains.Semantic
	similar := in.Domains.Similar && in.Image != ""
	if !semantic && !similar {
		return v, nil
	}
	selection := s.selection
	if gateHeld {
		selection = s.selectionLocked
	}
	id, gpu, cap, err := selection(ctx)
	if err != nil || !cap.Available {
		return v, err
	}
	v.model = id
	if similar {
		if strings.HasPrefix(in.Image, "q_") {
			v.picture, err = s.pictureVector(ctx, in.Image, id, gpu)
			if err != nil {
				return v, err
			}
		} else {
			v.file = in.Image
		}
	}
	if semantic {
		err = s.models.WithModel(ctx, id, gpu, func(m *models.Session) error {
			vals, err := m.Text(ctx, in.Text)
			if err == nil {
				v.text = vector.Encode(vals)
			}
			return err
		})
	}
	if errors.Is(err, models.ErrConflict) {
		err = problem{"imageModelMissing", "selected embedding model unavailable"}
	}
	return v, err
}

type problem struct{ code, message string }

func (e problem) Error() string { return e.message }
func (e problem) Code() string  { return e.code }

func (v vectorQuery) add(ctx context.Context, tx *sql.Tx, q *candidateQuery) error {
	if v.model == "" {
		return nil
	}
	spec, ok := (models.Spec{ID: v.model}).Embedding()
	if !ok {
		return fmt.Errorf("unknown embedding model %q", v.model)
	}
	if v.file != "" {
		err := tx.QueryRowContext(ctx, `SELECT (SELECT a.embedding FROM embeddings e JOIN `+spec.Table+` a ON a.rowid=e.rowid
            WHERE e.model_id=? AND e.content_hash=f.content_hash) FROM files f WHERE f.id=?`, v.model, v.file).Scan(&v.picture)
		if errors.Is(err, sql.ErrNoRows) {
			return problem{"notFound", "query file not found"}
		}
		if err != nil {
			return err
		}
	}
	for _, d := range []struct {
		name        string
		flag, limit int
		data        []byte
		min         float64
	}{
		{"semantic", 16, 200, v.text, spec.MinTextSimilarity},
		{"similar", 32, 90, v.picture, spec.MinImageSimilarity},
	} {
		if len(d.data) == 0 {
			continue
		}
		model := q.bind(v.model)
		// Restrict KNN to live content before taking the nearest K hashes.
		// Expand shared hashes to files and apply the per-domain file cap.
		exclude := q.authorization("f.group_id")
		if v.file != "" {
			exclude += " AND f.id<>" + q.bind(v.file)
		}
		q.ctes = append(q.ctes, d.name+`_nearest AS MATERIALIZED (SELECT rowid,distance FROM `+spec.Table+`
            WHERE embedding MATCH `+q.bind(d.data)+` AND k=`+q.bind(d.limit)+` AND rowid IN
            (SELECT e.rowid FROM embeddings e WHERE e.model_id=`+model+` AND EXISTS
             (SELECT 1 FROM files f WHERE f.content_hash=e.content_hash`+exclude+`)) ORDER BY distance)`)
		q.ctes = append(q.ctes, d.name+` AS (SELECT f.seq,max(-1.0,min(1.0,1-n.distance)) sim
            FROM `+d.name+`_nearest n JOIN embeddings e ON e.rowid=n.rowid JOIN files f ON f.content_hash=e.content_hash
            WHERE sim>=`+q.bind(d.min)+exclude+` ORDER BY sim DESC,rtrim(f.imported_at,'Z') DESC,f.seq DESC LIMIT `+q.bind(d.limit)+")")
		q.parts = append(q.parts, fmt.Sprintf("SELECT seq,%d field,5*sim score,NULL label,NULL source FROM %s", d.flag, d.name))
	}
	return nil
}
