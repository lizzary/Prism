// Package vector owns content-addressed embedding rows and their sqlite-vec payloads.
package vector

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"math"

	"prism/internal/models"
)

func Encode(values []float32) []byte {
	data := make([]byte, len(values)*4)
	for i, value := range values {
		binary.LittleEndian.PutUint32(data[4*i:], math.Float32bits(value))
	}
	return data
}

// Put runs in the same transaction as the file's successful index record.
// Identical content in multiple files shares one immutable model result.
func Put(ctx context.Context, tx *sql.Tx, modelID, hash, builtAt string, values []float32) error {
	spec, ok := (models.Spec{ID: modelID}).Embedding()
	if !ok || len(values) != spec.Dimension {
		return fmt.Errorf("invalid embedding dimension %d for %q", len(values), modelID)
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO embeddings(model_id,content_hash,built_at) VALUES(?,?,?) ON CONFLICT(model_id,content_hash) DO NOTHING", modelID, hash, builtAt)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+spec.Table+`(rowid,embedding)
		SELECT e.rowid,? FROM embeddings e WHERE model_id=? AND content_hash=?
		AND NOT EXISTS(SELECT 1 FROM `+spec.Table+" v WHERE v.rowid=e.rowid)", Encode(values), modelID, hash)
	return err
}

func Exists(ctx context.Context, tx *sql.Tx, modelID, hash string) (bool, error) {
	spec, ok := (models.Spec{ID: modelID}).Embedding()
	if !ok {
		return false, fmt.Errorf("unknown embedding model %q", modelID)
	}
	var found bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM embeddings e JOIN "+spec.Table+" v ON v.rowid=e.rowid WHERE model_id=? AND content_hash=?)", modelID, hash).Scan(&found)
	return found, err
}

// Prune checks references inside the write transaction, so a concurrent import
// cannot lose an embedding. Snapshot history can still reference absent files.
func Prune(ctx context.Context, tx *sql.Tx, undoHashes []string) error {
	var history bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM snapshots)").Scan(&history); err != nil || history {
		return err
	}
	undo, err := json.Marshal(undoHashes)
	if err != nil {
		return err
	}
	const orphan = "NOT EXISTS (SELECT 1 FROM files f WHERE f.content_hash=embeddings.content_hash) AND content_hash NOT IN (SELECT value FROM json_each(?))"
	for _, model := range models.Catalog() {
		if spec, ok := model.Embedding(); ok {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+spec.Table+" WHERE rowid IN (SELECT rowid FROM embeddings WHERE model_id=? AND "+orphan+")", model.ID, string(undo)); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM embeddings WHERE "+orphan, string(undo))
	return err
}
