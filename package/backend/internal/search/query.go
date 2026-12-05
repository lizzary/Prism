package search

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"strings"
	"unicode/utf8"

	"prism/internal/gallery"
)

type Domains struct {
	Tags        bool     `json:"tags"`
	Positive    bool     `json:"positive"`
	Negative    bool     `json:"negative"`
	Semantic    bool     `json:"semantic"`
	Similar     bool     `json:"similar"`
	Groups      []string `json:"groups"`
	ColorGroups []string `json:"colorGroups"`
}
type Input struct {
	Text    string  `json:"text"`
	Domains Domains `json:"domains"`
	Image   string  `json:"image"`
}

type TagHit struct {
	Label  string     `json:"label"`
	Source string     `json:"source"`
	Ranges []interval `json:"ranges"`
}
type Prompt struct {
	Field string `json:"field"`
	Excerpt
}
type FileHit struct {
	Sample
	Matched    []string `json:"matched"`
	Score      float64  `json:"score"`
	Tag        *TagHit  `json:"tag"`
	Prompt     *Prompt  `json:"prompt"`
	Similarity *float64 `json:"similarity"`
}
type Result struct {
	Total       int        `json:"total"`
	Terms       []string   `json:"terms"`
	Groups      []GroupHit `json:"groups"`
	ColorGroups []ColorHit `json:"colorGroups"`
	Files       []FileHit  `json:"files"`
}

type candidateQuery struct {
	groups []string
	ctes   []string
	parts  []string
	args   []any
}

func (q *candidateQuery) authorization(column string) string {
	if q.groups == nil {
		return ""
	}
	return " AND " + column + " IN (SELECT value FROM json_each(" + q.bind(jsonArg(q.groups)) + "))"
}

func (q *candidateQuery) bind(v any) string {
	q.args = append(q.args, v)
	return fmt.Sprintf("?%d", len(q.args))
}

func jsonArg[T any](v []T) string {
	// The only argument types here are strings, integers and structs of both.
	data, _ := json.Marshal(v)
	return string(data)
}

// Each part contributes one row per file and matched domain. Restrict to the
// selected groups/colours only for domains not already enabled globally.
func (q *candidateQuery) addScope(d Domains, board string) {
	if board != "" {
		q.ctes = append(q.ctes, "scope AS (SELECT seq FROM files WHERE group_id="+q.bind(board)+")")
		return
	}
	var sets []string
	if len(d.Groups) > 0 {
		sets = append(sets, "SELECT seq FROM files WHERE group_id IN (SELECT value FROM json_each("+q.bind(jsonArg(d.Groups))+"))")
	}
	if len(d.ColorGroups) > 0 {
		sets = append(sets, "SELECT file_seq seq FROM file_colors WHERE color_group_id IN (SELECT value FROM json_each("+q.bind(jsonArg(d.ColorGroups))+"))")
	}
	if len(sets) > 0 {
		q.ctes = append(q.ctes, "scope AS ("+strings.Join(sets, " UNION ")+")")
	}
}

func within(scoped bool, column string) string {
	if scoped {
		return " AND " + column + " IN scope"
	}
	return ""
}

type keyMatch struct {
	Word   int    `json:"w"`
	Key    string `json:"k"`
	Points int    `json:"p"`
}

func (q *candidateQuery) tagDomain(tags []TagCount, terms []string, scoped bool) {
	var matches []keyMatch
	for i, term := range terms {
		start := len(matches)
		for _, tag := range tags {
			if p := rank(tag.Key, term); p > 0 {
				matches = append(matches, keyMatch{i, tag.Key, p})
			}
		}
		if len(matches) == start {
			return
		}
	}
	q.ctes = append(q.ctes, `keys AS MATERIALIZED (
 SELECT value->>'w' word,value->>'k' key,value->>'p' points FROM json_each(`+q.bind(jsonArg(matches))+`)),
 visible AS (
 SELECT m.file_seq seq,k.word,k.points,replace(m.name,'_',' ') label,'model' source
 FROM keys k CROSS JOIN file_model_tags m ON m.key=k.key WHERE `+modelVisible+within(scoped, "m.file_seq")+`
 UNION ALL
 SELECT u.file_seq seq,k.word,k.points,u.label,'user' source
 FROM keys k CROSS JOIN file_user_tags u ON u.key=k.key WHERE `+userVisible+within(scoped, "u.file_seq")+`)`)
	if len(matches) == 1 {
		// A displayed key occurs once per file, so no grouping is needed.
		q.parts = append(q.parts, "SELECT seq,2 field,points score,label,source FROM visible")
		return
	}
	// SQLite's single max aggregate selects the label/source from the
	// row with the best per-word match.
	if len(terms) == 1 {
		q.parts = append(q.parts, "SELECT seq,2 field,max(points) score,label,source FROM visible GROUP BY seq")
		return
	}
	q.ctes = append(q.ctes, "best AS (SELECT seq,word,max(points) points,label,source FROM visible GROUP BY seq,word)")
	q.parts = append(q.parts, `SELECT seq,2 field,sum(points) score,
 max(label) FILTER(WHERE word=0) label,max(source) FILTER(WHERE word=0) source
 FROM best GROUP BY seq HAVING count(*)=`+q.bind(len(terms)))
}

func (q *candidateQuery) textDomain(terms []string, table, column string, flag, weight int, scoped bool) {
	var phrases []string
	for _, term := range terms {
		// Bound the FTS expression depth, leaving any extra terms for exact
		// substring checks. Quotes and operators in user text remain literal.
		if utf8.RuneCountInString(term) >= 3 && !strings.ContainsRune(term, 0) && len(phrases) < 32 {
			phrases = append(phrases, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
		}
	}
	where := []string{"1"}
	rowID := "rowid"
	if len(phrases) > 0 {
		where = append(where, table+" MATCH "+q.bind(column+" : ("+strings.Join(phrases, " AND ")+")"))
		// With both MATCH and rowid IN, SQLite may restart the entire FTS
		// query for each scoped file. Probe the FTS index once and then
		// check candidate row IDs against the scope.
		rowID = "+rowid"
	}
	// The tokenizer's built-in Unicode case folding can be broader than
	// our normalization. Confirm literal matches on normalized content.
	scan := terms
	if len(scan) == 1 {
		where = append(where, "instr("+column+","+q.bind(scan[0])+")>0")
	}
	if len(scan) > 1 {
		where = append(where, "NOT EXISTS (SELECT 1 FROM json_each("+q.bind(jsonArg(scan))+") WHERE instr("+column+",value)=0)")
	}
	q.parts = append(q.parts, fmt.Sprintf("SELECT rowid seq,%d field,%d score,NULL label,NULL source FROM %s WHERE ", flag, weight*len(terms), table)+strings.Join(where, " AND ")+within(scoped, rowID))
}

func (s *Service) candidates(ctx context.Context, tx *sql.Tx, version int64, terms []string, d Domains, board string) (candidateQuery, error) {
	var q candidateQuery
	scoped := len(d.Groups)+len(d.ColorGroups) > 0
	if !scoped && !d.Tags && !d.Positive && !d.Negative && !d.Semantic && !d.Similar {
		d.Tags, d.Positive = true, true
	}
	q.addScope(d, board)
	if d.Tags || scoped {
		tags, err := s.tags(ctx, tx, version)
		if err != nil {
			return q, err
		}
		q.tagDomain(tags, terms, board != "" || !d.Tags)
	}
	if d.Positive || scoped {
		q.textDomain(terms, "fts_prompts", "positive", 4, 2, board != "" || !d.Positive)
	}
	if d.Negative {
		q.textDomain(terms, "fts_prompts", "negative", 8, 1, board != "")
	}
	if board != "" {
		q.textDomain(terms, "fts_names", "search_name", 1, 0, true)
	}
	return q, nil
}

func (q *candidateQuery) combine() {
	q.ctes = append(q.ctes, "matches AS ("+strings.Join(q.parts, " UNION ALL ")+")")
}

func matched(flags int) []string {
	fields := make([]string, 0, 4)
	for i, name := range []string{"name", "tags", "positive", "negative", "semantic", "similar"} {
		if flags&(1<<i) != 0 {
			fields = append(fields, name)
		}
	}
	return fields
}

func (s *Service) Query(ctx context.Context, in Input) (Result, error) {
	out := Result{Terms: split(in.Text), Groups: []GroupHit{}, ColorGroups: []ColorHit{}, Files: []FileHit{}}
	vectors, err := s.prepareVectors(ctx, in, len(out.Terms) > 0, false)
	if err != nil {
		return out, err
	}
	release, err := s.session.Shared(ctx)
	if err != nil {
		return out, err
	}
	defer release()
	return s.query(ctx, in, out, vectors)
}

func (s *Service) query(ctx context.Context, in Input, out Result, vectors vectorQuery) (Result, error) {
	return s.queryPage(ctx, in, out, vectors, nil, 0, 180)
}

// QueryScoped uses the caller's shared gallery gate. The group restriction is
// applied before ranking, counting, KNN truncation and pagination.
func (s *Service) QueryScoped(ctx context.Context, in Input, groups []string, offset, limit int) (Result, error) {
	out := Result{Terms: split(in.Text), Groups: []GroupHit{}, ColorGroups: []ColorHit{}, Files: []FileHit{}}
	if len(groups) == 0 {
		return out, nil
	}
	v, err := s.prepareVectors(ctx, in, len(out.Terms) > 0, true)
	if err != nil {
		return out, err
	}
	return s.queryPage(ctx, in, out, v, groups, offset, limit)
}

func (s *Service) queryPage(ctx context.Context, in Input, out Result, vectors vectorQuery, groups []string, offset, limit int) (Result, error) {
	version := s.gallery.TagVersion()
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		if err := places(ctx, tx, in.Text, &out, groups); err != nil {
			return err
		}
		var q candidateQuery
		if len(out.Terms) != 0 {
			var err error
			q, err = s.candidates(ctx, tx, version, out.Terms, in.Domains, "")
			if err != nil {
				return err
			}
		}
		q.groups = groups
		if err := vectors.add(ctx, tx, &q); err != nil {
			return err
		}
		if len(q.parts) == 0 {
			return nil
		}
		q.combine()
		where := " WHERE 1" + q.authorization("f.group_id")
		if vectors.file != "" {
			where += " AND f.id<>" + q.bind(vectors.file)
		}
		q.ctes = append(q.ctes, `scored AS (
 SELECT seq,sum(score) score,sum(field) fields,max(label) label,max(source) source,max(score/5.0) FILTER(WHERE field>=16) similarity FROM matches GROUP BY seq),
 page AS (SELECT s.*,count(*) OVER () total,rtrim(f.imported_at,'Z') imported FROM scored s JOIN files f USING(seq)`+where+`
 ORDER BY score DESC,imported DESC,f.seq DESC LIMIT `+q.bind(limit)+" OFFSET "+q.bind(offset)+")")
		query := "WITH " + strings.Join(q.ctes, ",") + ` SELECT ` + gallery.FileRefColumns + `,g.id,g.name,p.total,p.score,p.fields,p.label,p.source,p.similarity,
 CASE WHEN p.fields&4 THEN coalesce(c.positive,'') WHEN p.fields&8 THEN coalesce(c.negative,'') ELSE '' END
 FROM page p JOIN files f USING(seq) JOIN groups g ON g.id=f.group_id LEFT JOIN file_comfy c ON c.file_seq=f.seq
 ORDER BY p.score DESC,p.imported DESC,p.seq DESC`
		err := each(ctx, tx, query, q.args, func(rows *sql.Rows) error {
			var h FileHit
			var flags int
			var label, source *string
			var prompt string
			if err := rows.Scan(append(h.File.ScanArgs(), &h.Group.ID, &h.Group.Name, &out.Total, &h.Score, &flags, &label, &source, &h.Similarity, &prompt)...); err != nil {
				return err
			}
			h.Matched = matched(flags)
			if label != nil {
				h.Tag = &TagHit{*label, *source, excerpt(*label, out.Terms, false).Ranges}
			}
			if prompt != "" {
				field := "negative"
				if flags&4 != 0 {
					field = "positive"
				}
				h.Prompt = &Prompt{field, excerpt(prompt, out.Terms, true)}
			}
			out.Files = append(out.Files, h)
			return nil
		})
		// An empty page has no row to carry the window count. Preserve the
		// total when the caller pages beyond the last match.
		if err == nil && offset > 0 && len(out.Files) == 0 {
			countQuery := "WITH " + strings.Join(q.ctes, ",") + " SELECT count(*) FROM scored JOIN files f USING(seq)" + where
			err = tx.QueryRowContext(ctx, countQuery, q.args...).Scan(&out.Total)
		}
		return err
	})
	return out, err
}
