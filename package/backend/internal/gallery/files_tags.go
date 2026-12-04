package gallery

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"prism/internal/events"
)

// Normalize is shared by tag identity, FTS documents and search.
func Normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(norm.NFKC.String(s)), func(r rune) bool { return r == '_' || unicode.IsSpace(r) }), " ")
}

type Tag struct {
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Source string   `json:"source"`
	Score  *float64 `json:"score"`
}

type fileKey struct {
	seq   int64
	group string
}

func lookupFile(ctx context.Context, tx *sql.Tx, id string) (fileKey, error) {
	var k fileKey
	err := tx.QueryRowContext(ctx, "SELECT seq, group_id FROM files WHERE id=?", id).Scan(&k.seq, &k.group)
	if errors.Is(err, sql.ErrNoRows) {
		return k, notFound()
	}
	return k, err
}

func visibleTags(ctx context.Context, tx *sql.Tx, seq int64) ([]Tag, error) {
	const q = `WITH visible AS (
 SELECT m.key,replace(m.name,'_',' ') name,'model' source,m.score,0 category,0 position FROM file_model_tags m
 WHERE file_seq=?1 AND NOT EXISTS(SELECT 1 FROM file_hidden_tags h WHERE h.file_seq=m.file_seq AND h.key=m.key))
 SELECT key,name,source,score FROM (
 SELECT * FROM visible UNION ALL SELECT key,label,'user',NULL,1,position FROM file_user_tags u
 WHERE file_seq=?1 AND NOT EXISTS(SELECT 1 FROM visible WHERE key=u.key))
 ORDER BY category,position,score DESC,key`
	rows, err := tx.QueryContext(ctx, q, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.Key, &t.Name, &t.Source, &t.Score); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

type labelKey struct{ key, label string }

func labels(values []string) []labelKey {
	out := make([]labelKey, 0, len(values))
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if utf8.RuneCountInString(v) > 60 {
			v = string([]rune(v)[:60])
		}
		k := Normalize(v)
		if k != "" && !seen[k] {
			out = append(out, labelKey{k, v})
			seen[k] = true
		}
	}
	return out
}

func addUserTag(ctx context.Context, tx *sql.Tx, seq int64, t labelKey) (bool, error) {
	var model, user bool
	const exists = `SELECT EXISTS(SELECT 1 FROM file_model_tags WHERE file_seq=?1 AND key=?2),
		EXISTS(SELECT 1 FROM file_user_tags WHERE file_seq=?1 AND key=?2)`
	if err := tx.QueryRowContext(ctx, exists, seq, t.key).Scan(&model, &user); err != nil {
		return false, err
	}
	if user {
		return false, nil
	}
	var res sql.Result
	var err error
	if model {
		res, err = tx.ExecContext(ctx, "DELETE FROM file_hidden_tags WHERE file_seq=? AND key=?", seq, t.key)
	} else {
		res, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO file_user_tags(file_seq,key,label,position) VALUES(?,?,?,(SELECT COALESCE(max(position)+1,0) FROM file_user_tags WHERE file_seq=?))`, seq, t.key, t.label, seq)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n != 0, err
}
func removeTag(ctx context.Context, tx *sql.Tx, seq int64, key string) (bool, error) {
	res, err := tx.ExecContext(ctx, "DELETE FROM file_user_tags WHERE file_seq=? AND key=?", seq, key)
	if err != nil {
		return false, err
	}
	users, _ := res.RowsAffected()
	res, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO file_hidden_tags SELECT file_seq,key FROM file_model_tags WHERE file_seq=? AND key=?", seq, key)
	if err != nil {
		return false, err
	}
	models, err := res.RowsAffected()
	return users+models != 0, err
}

func uniqueIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out
}

func (g *Service) TagVersion() int64 { return g.tagVersion.Load() }

func (g *Service) edited(groups []string, tags bool) {
	if len(groups) == 0 {
		return
	}
	if tags {
		g.tagVersion.Add(1)
	}
	g.session.Changed()
	if g.bus != nil {
		affected := uniqueIDs(groups)
		g.bus.InvalidateLibrary(affected...)
		g.bus.Emit(events.DomainEvent{Kind: "libraryChanged", Groups: affected})
	}
}

func (g *Service) BatchTags(ctx context.Context, ids, add, remove []string) ([]string, error) {
	additions, removals := labels(add), labels(remove)
	keys := map[string]bool{}
	for _, t := range additions {
		keys[t.key] = true
	}
	for _, t := range removals {
		if keys[t.key] {
			return nil, invalid("remove")
		}
	}
	changed := []string{}
	var groups []string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		for _, id := range uniqueIDs(ids) {
			k, err := lookupFile(ctx, tx, id)
			if err != nil {
				return err
			}
			modified := false
			for _, t := range additions {
				ok, err := addUserTag(ctx, tx, k.seq, t)
				if err != nil {
					return err
				}
				modified = modified || ok
			}
			for _, t := range removals {
				ok, err := removeTag(ctx, tx, k.seq, t.key)
				if err != nil {
					return err
				}
				modified = modified || ok
			}
			if modified {
				changed = append(changed, id)
				groups = append(groups, k.group)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	g.edited(groups, true)
	return changed, nil
}

func cleanNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 4000 {
		return "", invalid("note")
	}
	return note, nil
}
func (g *Service) BatchNotes(ctx context.Context, notes map[string]string) (map[string]string, error) {
	previous := make(map[string]string, len(notes))
	var groups []string
	err := g.session.Store.Write(ctx, func(tx *sql.Tx) error {
		for id, raw := range notes {
			note, err := cleanNote(raw)
			if err != nil {
				return err
			}
			var old, group string
			err = tx.QueryRowContext(ctx, "SELECT note,group_id FROM files WHERE id=?", id).Scan(&old, &group)
			if errors.Is(err, sql.ErrNoRows) {
				return notFound()
			}
			if err != nil {
				return err
			}
			previous[id] = old
			if old != note {
				if _, err = tx.ExecContext(ctx, "UPDATE files SET note=? WHERE id=?", note, id); err != nil {
					return err
				}
				groups = append(groups, group)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	g.edited(groups, false)
	return previous, nil
}

type TagSummary struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Count   int      `json:"count"`
	FileIDs []string `json:"fileIds"`
}
type NoteSummary struct {
	Count    int     `json:"count"`
	Distinct int     `json:"distinct"`
	Common   *string `json:"common"`
}
type FileSummary struct {
	Tags  []TagSummary `json:"tags"`
	Notes NoteSummary  `json:"notes"`
}

func (g *Service) Summary(ctx context.Context, ids []string) (FileSummary, error) {
	result := FileSummary{Tags: []TagSummary{}}
	tags := map[string]*TagSummary{}
	notes := map[string]bool{}
	err := g.session.Store.Read(ctx, func(tx *sql.Tx) error {
		for _, id := range uniqueIDs(ids) {
			var seq int64
			var note string
			if err := tx.QueryRowContext(ctx, "SELECT seq,note FROM files WHERE id=?", id).Scan(&seq, &note); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return notFound()
				}
				return err
			}
			notes[note] = true
			if note != "" {
				result.Notes.Count++
			}
			visible, err := visibleTags(ctx, tx, seq)
			if err != nil {
				return err
			}
			for _, t := range visible {
				v := tags[t.Key]
				if v == nil {
					v = &TagSummary{Key: t.Key, Name: t.Name, Source: t.Source}
					tags[t.Key] = v
				}
				if v.Source != t.Source {
					v.Source = "mixed"
				}
				if t.Source == "model" {
					v.Name = t.Name
				}
				v.FileIDs = append(v.FileIDs, id)
				v.Count++
			}
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if len(notes) == 1 {
		for n := range notes {
			result.Notes.Common = &n
		}
	}
	delete(notes, "")
	result.Notes.Distinct = len(notes)
	for _, v := range tags {
		result.Tags = append(result.Tags, *v)
	}
	sort.Slice(result.Tags, func(i, j int) bool {
		a, b := result.Tags[i], result.Tags[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Key < b.Key
	})
	return result, nil
}

func sameTags(a, b []Tag) bool {
	return slices.EqualFunc(a, b, func(x, y Tag) bool { return x.Key == y.Key && x.Name == y.Name && x.Source == y.Source })
}
