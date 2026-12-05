package gallery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"prism/internal/media"
	"prism/internal/platform"
	"prism/internal/stats/activity"
)

const gracePeriod = 10 * time.Minute

// FileDocument carries stable IDs and ordered relations across undo and snapshots.
type FileDocument struct {
	ID          string             `json:"id"`
	GroupID     string             `json:"groupId"`
	StoredName  string             `json:"storedName"`
	Name        string             `json:"name"`
	Ext         string             `json:"ext"`
	Kind        string             `json:"kind"`
	Width       int                `json:"width"`
	Height      int                `json:"height"`
	Size        int64              `json:"size"`
	MetaRev     int64              `json:"metaRev"`
	Duration    *float64           `json:"duration"`
	ContentHash string             `json:"contentHash"`
	CreatedAt   string             `json:"createdAt"`
	ImportedAt  string             `json:"importedAt"`
	Note        string             `json:"note"`
	Position    *int               `json:"position"`
	Tone        *string            `json:"tone"`
	Relations   map[string][][]any `json:"relations"`
}

type deletedFile struct {
	deletedDay string
	doc        FileDocument
	cover      *int
	expires    time.Time
}

type DocumentRelation struct{ Table, Columns, Order string }

// DocumentRelations defines the table, field order and stable row order of each file relation.
func DocumentRelations() []DocumentRelation {
	return []DocumentRelation{
		{"file_model_tags", "key,name,score", "key"},
		{"file_user_tags", "key,label,position", "position,key"},
		{"file_hidden_tags", "key", "key"},
		{"file_comfy", "model,seed,positive,negative,sampler,scheduler,steps,cfg,denoise", "file_seq"},
		{"index_records", "kind,built_by,built_at,content_hash,failed", "kind"},
		{"file_colors", "config_id,color_group_id", "config_id"},
	}
}

func readDeleted(ctx context.Context, tx *sql.Tx, id string) (*deletedFile, error) {
	a := &deletedFile{expires: time.Now().Add(gracePeriod)}
	d := &a.doc
	d.Relations = make(map[string][][]any)
	var seq int64
	const q = `SELECT f.seq,f.id,f.group_id,f.stored_name,f.name,f.ext,f.kind,f.width,f.height,f.duration,f.size,f.content_hash,f.created_at,f.imported_at,f.position,f.note,f.tone,f.meta_rev,c.ord FROM files f LEFT JOIN group_covers c ON c.file_seq=f.seq WHERE f.id=?`
	err := tx.QueryRowContext(ctx, q, id).Scan(&seq, &d.ID, &d.GroupID, &d.StoredName, &d.Name, &d.Ext, &d.Kind, &d.Width, &d.Height, &d.Duration, &d.Size, &d.ContentHash, &d.CreatedAt, &d.ImportedAt, &d.Position, &d.Note, &d.Tone, &d.MetaRev, &a.cover)
	if err != nil {
		return nil, err
	}
	for _, r := range DocumentRelations() {
		rows, err := tx.QueryContext(ctx, "SELECT "+r.Columns+" FROM "+r.Table+" WHERE file_seq=? ORDER BY "+r.Order, seq)
		if err != nil {
			return nil, err
		}
		var entries [][]any
		n := 1 + strings.Count(r.Columns, ",")
		for rows.Next() {
			values := make([]any, n)
			pointers := make([]any, n)
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				return nil, err
			}
			entries = append(entries, values)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			d.Relations[r.Table] = entries
		}
	}
	return a, nil
}

func (d *FileDocument) restore(ctx context.Context, tx *sql.Tx, dest destination, previousSeq *int64) (int64, error) {
	var seq int64
	name := d.Name
	if dest.stored != d.StoredName {
		name = dest.display
	}
	const q = `INSERT INTO files(seq,id,group_id,stored_name,name,ext,kind,width,height,duration,size,content_hash,created_at,imported_at,position,note,tone,meta_rev,search_name) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING seq`
	err := tx.QueryRowContext(ctx, q, previousSeq, d.ID, d.GroupID, dest.stored, name, d.Ext, d.Kind, d.Width, d.Height, d.Duration, d.Size, d.ContentHash, d.CreatedAt, d.ImportedAt, d.Position, d.Note, d.Tone, d.MetaRev, Normalize(name+"."+d.Ext)).Scan(&seq)
	if err != nil {
		return 0, err
	}
	for _, r := range DocumentRelations() {
		for _, row := range d.Relations[r.Table] {
			if len(row) != 1+strings.Count(r.Columns, ",") {
				return 0, fmt.Errorf("invalid %s row", r.Table)
			}
			if r.Table == "file_colors" {
				_, err = tx.ExecContext(ctx, `INSERT INTO file_colors SELECT ?,c.config_id,c.id FROM color_groups c JOIN color_configs cfg ON cfg.id=c.config_id WHERE c.config_id=? AND c.id=? AND cfg.group_id=?`, seq, row[0], row[1], d.GroupID)
			} else {
				args := append([]any{seq}, row...)
				_, err = tx.ExecContext(ctx, "INSERT INTO "+r.Table+"(file_seq,"+r.Columns+") VALUES(?"+strings.Repeat(",?", len(row))+")", args...)
			}
			if err != nil {
				return 0, err
			}
		}
	}
	return seq, updateFTS(ctx, tx, seq)
}

// RestoreDocument recreates a persisted file and all its search and metadata rows.
func RestoreDocument(ctx context.Context, tx *sql.Tx, d *FileDocument, previousSeq *int64) (int64, error) {
	return d.restore(ctx, tx, destination{stored: d.StoredName, display: d.Name}, previousSeq)
}

func restoreCover(ctx context.Context, tx *sql.Tx, group string, seq int64, index int) error {
	// Unedited cover lists retain their ordinal gaps after cascade deletion.
	// Filling a gap also restores the exact order when users undo in batches.
	res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO group_covers(group_id,file_seq,ord) VALUES(?,?,?)", group, seq, index)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT file_seq FROM group_covers WHERE group_id=? ORDER BY ord", group)
	if err != nil {
		return err
	}
	var seqs []int64
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		seqs = append(seqs, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(seqs) >= 8 {
		return err
	}
	index = min(index, len(seqs))
	seqs = append(seqs, 0)
	copy(seqs[index+1:], seqs[index:])
	seqs[index] = seq
	if _, err = tx.ExecContext(ctx, "DELETE FROM group_covers WHERE group_id=?", group); err != nil {
		return err
	}
	for ord, s := range seqs {
		if _, err = tx.ExecContext(ctx, "INSERT INTO group_covers(group_id,file_seq,ord) VALUES(?,?,?)", group, s, ord); err != nil {
			return err
		}
	}
	return nil
}

type trashMove struct{ id, group, stored string }

func validPathPart(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && name != "."
}
func (m trashMove) path() string   { return filepath.Join("trash", m.id, m.stored) }
func (m trashMove) source() string { return filepath.Join(mediaDir(m.group), m.stored) }

func (m trashMove) stage(root *os.Root) error {
	if !validPathPart(m.id) || !validPathPart(m.group) || !validPathPart(m.stored) {
		return errors.New("invalid stored media path")
	}
	dir := filepath.Dir(m.path())
	if err := root.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if _, err := root.Lstat(m.path()); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("trash destination occupied: %s", m.id)
	}
	return platform.RenameWithin(root, m.source(), m.path())
}

func reverseMoves(root *os.Root, moves []trashMove) error {
	var err error
	for _, m := range moves {
		if e := platform.RenameWithin(root, m.path(), m.source()); e != nil {
			err = errors.Join(err, e)
		} else {
			_ = root.Remove(filepath.Dir(m.path()))
		}
	}
	return err
}

// Recycle operates on regular files under trash only. Never follow an ancestor
// link into another folder when handing an absolute path to the native shell.
func (g *Service) recycle(rel string) error {
	base := filepath.Join(g.session.Path, "trash")
	abs := filepath.Join(g.session.Path, rel)
	resolved, err := filepath.EvalSymlinks(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	sub, err := filepath.Rel(base, resolved)
	if err != nil || !filepath.IsLocal(sub) || sub == "." || filepath.Clean(resolved) != filepath.Clean(abs) {
		return fmt.Errorf("unsafe trash entry: %s", rel)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected regular trash file: %s", rel)
	}
	return platform.Recycle(abs)
}

func (g *Service) dispose(root *os.Root, m trashMove) error {
	if err := g.recycle(m.path()); err != nil {
		return err
	}
	if err := root.Remove(filepath.Dir(m.path())); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (g *Service) armTrashTimer() {
	if g.trashTimer != nil {
		g.trashTimer.Stop()
		g.trashTimer = nil
	}
	if len(g.trash) == 0 {
		return
	}
	var next time.Time
	for _, a := range g.trash {
		if next.IsZero() || a.expires.Before(next) {
			next = a.expires
		}
	}
	g.trashTimer = time.AfterFunc(time.Until(next), func() {
		g.filesMu.Lock()
		defer g.filesMu.Unlock()
		if err := g.expire(false); err != nil {
			slog.Warn("recycling expired files", "error", err)
		}
		g.armTrashTimer()
	})
}
func (g *Service) expire(all bool) error {
	if len(g.trash) == 0 {
		return nil
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	var result error
	for id, a := range g.trash {
		if all || !time.Now().Before(a.expires) {
			m := trashMove{id, a.doc.GroupID, a.doc.StoredName}
			result = errors.Join(result, g.dispose(root, m))
			delete(g.trash, id)
		}
	}
	return result
}
func (g *Service) CloseFiles() error {
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	if g.trashTimer != nil {
		g.trashTimer.Stop()
		g.trashTimer = nil
	}
	return g.expire(true)
}

// WithUndoHashes keeps deletions and restores from changing content ownership
// during the opening maintenance sweep.
func (g *Service) WithUndoHashes(ctx context.Context, sweep func([]string) error) error {
	release, err := g.MediaReadLock(ctx)
	if err != nil {
		return err
	}
	defer release()
	hashes := make([]string, 0, len(g.trash))
	for _, d := range g.trash {
		hashes = append(hashes, d.doc.ContentHash)
	}
	return sweep(hashes)
}

// RecoverFiles repairs a delete that had moved its bytes but had not committed.
// Committed deletions lost their undo documents and can now be recycled.
func (g *Service) RecoverFiles(ctx context.Context) error {
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := os.ReadDir(filepath.Join(g.session.Path, "trash"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := filepath.Join("trash", entry.Name())
		if !entry.IsDir() {
			if err := g.recycle(rel); err != nil {
				return err
			}
			continue
		}
		dir, err := root.Open(rel)
		if err != nil {
			return err
		}
		names, err := dir.Readdirnames(-1)
		dir.Close()
		if err != nil {
			return err
		}
		var group, stored string
		err = g.session.Store.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, "SELECT group_id,stored_name FROM files WHERE id=?", entry.Name()).Scan(&group, &stored)
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, name := range names {
			staged := filepath.Join(rel, name)
			if group != "" {
				source := filepath.Join(mediaDir(group), stored)
				original, err := root.Lstat(source)
				switch {
				case err == nil:
					candidate, err := root.Lstat(staged)
					if err != nil {
						return err
					}
					// Recovery has finalized the committed restore. Undo may
					// have numbered the destination if the old name was occupied.
					if original.Mode().IsRegular() && os.SameFile(original, candidate) {
						if err := root.Remove(staged); err != nil {
							return err
						}
						continue
					}
				case errors.Is(err, os.ErrNotExist):
					// A cross-group move may have numbered the destination.
					// SQLite records which pathname owns these staged bytes.
					if !validPathPart(stored) || !validPathPart(group) || len(names) != 1 {
						return fmt.Errorf("ambiguous staged original for %s", entry.Name())
					}
					if err := platform.RenameWithin(root, staged, source); err != nil {
						return err
					}
					continue
				default:
					return err
				}
			}
			if err = g.recycle(staged); err != nil {
				return err
			}
		}
		if err = root.Remove(rel); err != nil {
			return err
		}
	}
	return nil
}

func (g *Service) DeleteFiles(ctx context.Context, ids []string) (int, error) {
	g.placementMu.Lock()
	defer g.placementMu.Unlock()
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	if err := g.retryPlacement(ctx); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var staged []trashMove
	var docs []*deletedFile
	var groups []string
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		now := time.Now()
		var bytes int64
		for _, id := range uniqueIDs(ids) {
			a, err := readDeleted(ctx, tx, id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			m := trashMove{id, a.doc.GroupID, a.doc.StoredName}
			if err = m.stage(root); err != nil {
				return err
			}
			staged = append(staged, m)
			if _, err = tx.ExecContext(ctx, "DELETE FROM files WHERE id=?", id); err != nil {
				return err
			}
			docs = append(docs, a)
			a.deletedDay = now.Format(time.DateOnly)
			bytes += a.doc.Size
			groups = append(groups, m.group)
		}
		if len(docs) == 0 {
			return nil
		}
		return activity.Delta(ctx, tx, now, activity.Change{Removed: len(docs)}, -len(docs), -bytes)
	})
	if err != nil {
		return 0, errors.Join(err, reverseMoves(root, staged))
	}
	if len(docs) > 0 {
		if g.trash == nil {
			g.trash = map[string]*deletedFile{}
		}
		var bytes int64
		for _, a := range docs {
			g.trash[a.doc.ID] = a
			bytes += a.doc.Size
		}
		g.armTrashTimer()
		g.tagVersion.Add(1)
		g.changed(uniqueIDs(groups)...)
		g.fileEvent("filesDeleted", groups, len(docs), bytes)
	}
	return len(docs), nil
}

func (g *Service) RestoreFiles(ctx context.Context, ids []string) (int, error) {
	g.placementMu.Lock()
	defer g.placementMu.Unlock()
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	if err := g.retryPlacement(ctx); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var docs []*deletedFile
	for _, id := range uniqueIDs(ids) {
		if a := g.trash[id]; a != nil && time.Now().Before(a.expires) {
			docs = append(docs, a)
		}
	}
	sort.SliceStable(docs, func(i, j int) bool { a, b := docs[i].cover, docs[j].cover; return a != nil && (b == nil || *a < *b) })
	type placedFile struct{ id, partial, final, trash string }
	var placed []placedFile
	var groups []string
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		var bytes int64
		reversed := make(map[string]int)
		for _, a := range docs {
			d := &a.doc
			dest, err := g.destination(ctx, tx, root, d.GroupID, d.StoredName, d.Ext, "keep")
			if err != nil {
				return err
			}
			m := trashMove{d.ID, d.GroupID, d.StoredName}
			final := filepath.Join(mediaDir(d.GroupID), dest.stored)
			partial := final + ".prism-partial"
			// Keep the staged source until commit, allowing retry after a transaction failure.
			if err := root.Link(m.path(), partial); err != nil {
				// FAT and some network volumes cannot create hard links. Keep the
				// original trash copy until the restored document has committed.
				if err := media.Stage(ctx, g.session.Path, d.GroupID, dest.stored, filepath.Join(g.session.Path, m.path())); err != nil {
					return err
				}
			}
			placed = append(placed, placedFile{d.ID, partial, final, m.path()})
			seq, err := d.restore(ctx, tx, dest, nil)
			if err != nil {
				return err
			}
			if a.cover != nil {
				if err := restoreCover(ctx, tx, d.GroupID, seq, *a.cover); err != nil {
					return err
				}
			}
			groups = append(groups, d.GroupID)
			bytes += d.Size
			reversed[a.deletedDay]++
		}
		if len(placed) == 0 {
			return nil
		}
		for day, count := range reversed {
			if _, err := tx.ExecContext(ctx, "UPDATE activity_days SET removed=max(0,removed-?) WHERE day=?", count, day); err != nil {
				return err
			}
		}
		return activity.Delta(ctx, tx, time.Now(), activity.Change{}, len(placed), bytes)
	})
	if err != nil {
		for _, p := range placed {
			err = errors.Join(err, root.Remove(p.partial))
		}
		return 0, err
	}
	for _, p := range placed {
		if e := platform.RenameWithin(root, p.partial, p.final); e != nil {
			g.pendingPlacement = true
			err = errors.Join(err, e)
		}
		if e := root.Remove(p.trash); e != nil && !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
		_ = root.Remove(filepath.Dir(p.trash))
		delete(g.trash, p.id)
	}
	if len(placed) > 0 {
		g.tagVersion.Add(1)
		g.changed(uniqueIDs(groups)...)
		var bytes int64
		for _, a := range docs {
			bytes += a.doc.Size
		}
		g.fileEvent("filesRestored", groups, len(placed), bytes)
		g.armTrashTimer()
	}
	return len(placed), err
}

func (g *Service) DeleteGroup(ctx context.Context, id string) (int, error) {
	g.placementMu.Lock()
	defer g.placementMu.Unlock()
	g.filesMu.Lock()
	defer g.filesMu.Unlock()
	if err := g.retryPlacement(ctx); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(g.session.Path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var staged []trashMove
	var bytes int64
	err = g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := requireGroup(ctx, tx, id); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id,stored_name,size FROM files WHERE group_id=?", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m := trashMove{group: id}
			var size int64
			if err = rows.Scan(&m.id, &m.stored, &size); err != nil {
				return err
			}
			if err = m.stage(root); err != nil {
				return err
			}
			staged = append(staged, m)
			bytes += size
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		_, err = tx.ExecContext(ctx, "DELETE FROM groups WHERE id=?", id)
		if err != nil || len(staged) == 0 {
			return err
		}
		return activity.Delta(ctx, tx, time.Now(), activity.Change{Removed: len(staged)}, -len(staged), -bytes)
	})
	if err != nil {
		return 0, errors.Join(err, reverseMoves(root, staged))
	}
	for _, m := range staged {
		err = errors.Join(err, g.dispose(root, m))
	}
	for key, a := range g.trash {
		if a.doc.GroupID == id {
			err = errors.Join(err, g.dispose(root, trashMove{key, id, a.doc.StoredName}))
			delete(g.trash, key)
		}
	}
	g.armTrashTimer()
	// Only remove empty folders. Files placed here by the user are not owned by the gallery.
	_ = root.Remove(mediaDir(id))
	_ = root.Remove(filepath.Dir(mediaDir(id)))
	g.tagVersion.Add(1)
	g.changed(id)
	if g.bus != nil {
		g.bus.Publish("mcp", nil)
	}
	g.fileEvent("filesDeleted", []string{id}, len(staged), bytes)
	return len(staged), err
}
