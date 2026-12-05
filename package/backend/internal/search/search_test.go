package search

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"prism/internal/gallery"
	"prism/internal/library"
)

func service(t testing.TB) *Service {
	t.Helper()
	s, err := library.Open(t.Context(), t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return New(s, gallery.New(s, nil), nil, nil)
}

func write(t testing.TB, s *Service, sqlText string) {
	t.Helper()
	if err := s.session.Store.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.ExecContext(t.Context(), sqlText); return err }); err != nil {
		t.Fatal(err)
	}
}

func seed(t *testing.T) *Service {
	s := service(t)
	write(t, s, `INSERT INTO groups(id,name,position,created_at) VALUES('g1','😀Ｓｔａｒ__Ｓｋｙ',1,''),('g2','Star Sky',2,'');
 INSERT INTO color_configs VALUES('cfg','g1','A',0),('inactive','g1','B',1);
 INSERT INTO color_groups VALUES('c1','cfg','Star Sky','#112233',0),('c2','inactive','Star Sky','#334455',0);
 UPDATE groups SET active_config_id='cfg' WHERE id='g1';
 INSERT INTO files(seq,id,group_id,name,stored_name,search_name,kind,ext,width,height,size,content_hash,created_at,imported_at)
 VALUES(1,'f1','g1','Star Sky','one.png','star sky.png','image','png',1,1,1,'a','','2025-01-01T00:00:00Z'),
 (2,'f2','g1','two','two.png','two.png','image','png',2,2,2,'b','','2025-01-02T00:00:00Z'),
 (3,'f3','g2','three','three.png','three.png','image','png',3,3,3,'c','','2025-01-03T00:00:00Z'),
 (4,'f4','g2','four','four.png','four.png','image','png',4,4,4,'d','','2025-01-04T00:00:00Z');
 INSERT INTO file_colors VALUES(2,'cfg','c1');
 INSERT INTO file_model_tags VALUES(1,'star sky','star_sky',.9),(1,'hidden','hidden',1),(1,'猫','猫',.8),(2,'猫','猫',.7);
 INSERT INTO file_hidden_tags VALUES(1,'hidden');
 INSERT INTO file_user_tags VALUES(1,'star sky','star sky',0),(2,'star skylight','Star__Skylight',0),(3,'a star sky','A Star Sky',0),(3,'猫','猫',1);
 INSERT INTO file_comfy(file_seq,positive,negative) VALUES(1,'😀ＳＴＡＲ__ＳＫＹ，猫','STAR_SKY'),(2,'猫','Star_Sky 猫'),(3,'😀ＳＴＡＲ__ＳＫＹ',''),(4,'STAR SKY 猫','');
 INSERT INTO fts_names(rowid,search_name) SELECT seq,search_name FROM files;
 INSERT INTO fts_prompts(rowid,positive,negative) VALUES(1,'😀star sky,猫','star sky'),(2,'猫','star sky 猫'),(3,'😀star sky',''),(4,'star sky 猫','');`)
	return s
}
func TestSearchRules(t *testing.T) {
	s := seed(t)
	for _, tc := range []struct {
		name, text string
		d          Domains
		ids        []string
		scores     []float64
	}{
		{"default and imported tie", "Ｓｔａｒ___ＳＫＹ", Domains{}, []string{"f1", "f3", "f2", "f4"}, []float64{8, 5, 4, 2}},
		{"tags all words", "star sky、猫", Domains{Tags: true}, []string{"f1", "f2", "f3"}, []float64{12, 10, 9}},
		{"positive and negative union", "ＳＴＡＲ__ＳＫＹ， 猫", Domains{Positive: true, Negative: true}, []string{"f4", "f1", "f2"}, []float64{4, 4, 2}},
		{"group forces tags and positive", "star sky", Domains{Groups: []string{"g1"}}, []string{"f1", "f2"}, []float64{8, 4}},
		{"color only", "star sky", Domains{ColorGroups: []string{"c1"}}, []string{"f2"}, []float64{4}},
		{"scope and global union", "star sky", Domains{Groups: []string{"g1"}, Positive: true}, []string{"f1", "f2", "f4", "f3"}, []float64{8, 4, 2, 2}},
		{"empty", ", ， 、 ", Domains{}, nil, nil},
		{"hidden", "hidden", Domains{}, nil, nil},
		{"vector only", "star sky", Domains{Semantic: true, Similar: true}, nil, nil},
		{"no cross domain combining", "light,猫", Domains{Positive: true}, nil, nil},
		{"literal FTS syntax", `" OR NEAR(*)`, Domains{}, nil, nil},
		{"short CJK", "猫", Domains{Positive: true}, []string{"f4", "f2", "f1"}, []float64{2, 2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := s.Query(t.Context(), Input{Text: tc.text, Domains: tc.d})
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			var scores []float64
			for _, h := range res.Files {
				ids = append(ids, h.File.ID)
				scores = append(scores, h.Score)
			}
			if res.Total != len(tc.ids) || !slices.Equal(tc.ids, ids) || !slices.Equal(tc.scores, scores) {
				t.Fatalf("got %v (%v), total %d", ids, scores, res.Total)
			}
		})
	}
	res, err := s.Query(t.Context(), Input{Text: "STAR_SKY"})
	if err != nil {
		t.Fatal(err)
	}
	h := res.Files[0]
	if h.Tag.Source != "model" || h.Tag.Label != "star sky" || h.Prompt.Field != "positive" || !slices.Equal(h.Prompt.Ranges, []interval{{2, 11}}) || !slices.Equal(h.Matched, []string{"tags", "positive"}) {
		t.Fatalf("highlights = %+v %+v, matched %v", h.Tag, h.Prompt, h.Matched)
	}
	if len(res.Groups) != 2 || res.Groups[0].ID != "g2" || !slices.Equal(res.Groups[1].Ranges, []interval{{2, 11}}) || res.Groups[1].Cover.ID != "f2" || res.Groups[1].FileCount != 2 {
		t.Fatalf("groups=%+v", res.Groups)
	}
	if len(res.ColorGroups) != 2 || res.ColorGroups[0].Group.ID != "g1" || res.ColorGroups[0].Config != "A" || res.ColorGroups[0].FileCount != 1 {
		t.Fatalf("colors=%+v", res.ColorGroups)
	}
}

func TestNormalizationAndSnippet(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{" _ＦＯＯ__ BAR_  ,  猫， 夜 空、 、", []string{"foo bar", "猫", "夜 空"}},
		{"e\u0301,ﬃ", []string{"é", "ffi"}}, {" ", []string{}},
	} {
		if got := split(tc.text); !slices.Equal(got, tc.want) {
			t.Fatalf("%q => %v", tc.text, got)
		}
	}
	for _, tc := range []struct {
		text, term string
		want       interval
	}{
		{"😀e\u0301___ﬃ", "é ffi", interval{2, 8}}, {"  😀 ＳＴＡＲ__ＳＫＹ", "star sky", interval{5, 14}},
		{"光と月", "月", interval{2, 3}},
	} {
		if got := excerpt(tc.text, []string{tc.term}, false); !slices.Equal(got.Ranges, []interval{tc.want}) {
			t.Fatalf("%q => %+v", tc.text, got)
		}
	}
	v := excerpt(strings.Repeat("x", 100)+"猫"+strings.Repeat("y", 100), []string{"猫"}, true)
	if !strings.HasPrefix(v.Text, "…") || !strings.HasSuffix(v.Text, "…") || v.Ranges[0] != (interval{47, 48}) {
		t.Fatalf("%+v", v)
	}
}

func TestBoardAndTags(t *testing.T) {
	s := seed(t)
	for _, tc := range []struct {
		text   string
		files  []BoardFile
		colors []string
	}{
		{"star,sky", []BoardFile{{"f1", []string{"name", "tags", "positive", "negative"}}, {"f2", []string{"tags", "negative"}}}, []string{"c1"}},
		{"SKY.PNG", []BoardFile{{"f1", []string{"name"}}}, []string{}},
		{"", []BoardFile{}, []string{}},
	} {
		got, err := s.Find(t.Context(), "g1", tc.text)
		if err != nil || !reflect.DeepEqual(got.Files, tc.files) || !slices.Equal(got.ColorGroups, tc.colors) {
			t.Fatalf("%q got %+v %v", tc.text, got, err)
		}
	}
	idx, err := s.TagIndex(t.Context())
	if err != nil || idx.Files != 4 || len(idx.Tags) != 4 || idx.Tags[0] != (TagCount{"猫", "猫", 3, 1, "model"}) {
		t.Fatalf("index = %+v %v", idx, err)
	}
	samples, err := s.Samples(t.Context(), " 猫 ", 2)
	if err != nil || len(samples) != 2 || samples[0].File.ID != "f3" || samples[1].File.ID != "f2" {
		t.Fatalf("samples %+v %v", samples, err)
	}
	if _, err := s.gallery.BatchTags(t.Context(), []string{"f1"}, []string{"NEW_TAG"}, nil); err != nil {
		t.Fatal(err)
	}
	idx, err = s.TagIndex(t.Context())
	if err != nil || !slices.Contains(idx.Tags, TagCount{"new tag", "NEW_TAG", 1, 1, "user"}) {
		t.Fatalf("cache %+v %v", idx, err)
	}
}
func TestLimits(t *testing.T) {
	s := service(t)
	populate(t, s, 200)
	res, err := s.Query(t.Context(), Input{Text: "scene", Domains: Domains{Tags: true}})
	if err != nil || res.Total != 200 || len(res.Files) != 180 {
		t.Fatalf("files %d total %d %v", len(res.Files), res.Total, err)
	}
	board, err := s.Find(t.Context(), "g0", "scene")
	if err != nil || len(board.Files) != 200 {
		t.Fatalf("board %d %v", len(board.Files), err)
	}
	write(t, s, `WITH RECURSIVE x(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM x WHERE i<8)
 INSERT INTO groups(id,name,position,created_at) SELECT 'gx'||i,'palette'||i,i,'' FROM x`)
	res, err = s.Query(t.Context(), Input{Text: "palette"})
	if err != nil || len(res.Groups) != 6 || len(res.ColorGroups) != 8 || res.ColorGroups[0].Name != "palette 0" {
		t.Fatalf("places: %+v %+v, %v", res.Groups, res.ColorGroups, err)
	}
}

func TestEachWordTakesBestTagAndStaysInDomain(t *testing.T) {
	s := seed(t)
	write(t, s, `INSERT INTO file_user_tags VALUES(1,'a star skydome','A Star Skydome',1),(1,'star skylight','Star Skylight',2);
 INSERT INTO file_model_tags VALUES(3,'长须猫','长须猫',1);
 UPDATE file_comfy SET positive='乌云里的长须猫在看月亮' WHERE file_seq=4;
 UPDATE fts_prompts SET positive='乌云里的长须猫在看月亮' WHERE rowid=4`)
	for _, tc := range []struct {
		text    string
		domains Domains
		ids     []string
		scores  []float64
	}{
		{"star sky", Domains{Tags: true}, []string{"f1", "f2", "f3"}, []float64{6, 4, 3}},
		{"长须猫", Domains{}, []string{"f3", "f4"}, []float64{6, 2}},
		{"a star sky,😀", Domains{}, nil, nil}, // f3 has one word in tags and one in its prompt.
	} {
		got, err := s.Query(t.Context(), Input{Text: tc.text, Domains: tc.domains})
		if err != nil || got.Total != len(tc.ids) {
			t.Fatalf("%q got %v, %v", tc.text, got, err)
		}
		for i, h := range got.Files {
			if h.File.ID != tc.ids[i] || h.Score != tc.scores[i] {
				t.Fatalf("%q got %+v", tc.text, h)
			}
		}
	}
}
func populate(t testing.TB, s *Service, n int) {
	t.Helper()
	write(t, s, fmt.Sprintf(`WITH RECURSIVE x(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM x WHERE i<(%[1]d-1)/50000)
 INSERT INTO groups(id,name,position,created_at) SELECT 'g'||i,'group'||i,i,'' FROM x;
 INSERT INTO color_configs SELECT 'cfg'||id,id,'colors',0 FROM groups;
 UPDATE groups SET active_config_id='cfg'||id;
 WITH RECURSIVE x(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM x WHERE i<149)
 INSERT INTO color_groups SELECT c.id||'-'||i,c.id,'palette '||i,'#112233',i FROM color_configs c CROSS JOIN x;
 WITH RECURSIVE x(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM x WHERE i<%[1]d-1)
 INSERT INTO files(seq,id,group_id,name,stored_name,search_name,kind,ext,width,height,size,content_hash,created_at,imported_at)
 SELECT i+1,'f'||i,'g'||(i/50000),'scene'||i,'scene'||i||'.png','scene'||i||'.png','image','png',10,10,100,'abc','','2025-01-01T00:00:00Z' FROM x;
 INSERT INTO file_colors SELECT seq,'cfg'||group_id,'cfg'||group_id||'-'||(seq%%150) FROM files;
 INSERT INTO file_user_tags SELECT seq,'scene','scene',0 FROM files;
 INSERT INTO file_user_tags SELECT seq,'subject '||(seq%%100),'subject '||(seq%%100),1 FROM files;
 INSERT INTO file_comfy(file_seq,positive,negative) SELECT seq,'a landscape of subject '||(seq%%100),'a figure' FROM files;
 INSERT INTO fts_prompts(rowid,positive,negative) SELECT file_seq,positive,negative FROM file_comfy;
 INSERT INTO fts_names(rowid,search_name) SELECT seq,search_name FROM files;`, n))
}

func BenchmarkText100K(b *testing.B) {
	s := service(b)
	populate(b, s, 100000)
	if _, err := s.TagIndex(b.Context()); err != nil {
		b.Fatal(err)
	}
	b.Run("search", func(b *testing.B) {
		for b.Loop() {
			res, err := s.Query(b.Context(), Input{Text: "subject 27"})
			if err != nil || res.Total != 1000 {
				b.Fatalf("%d %v", res.Total, err)
			}
		}
	})
	b.Run("board50K", func(b *testing.B) {
		for b.Loop() {
			res, err := s.Find(b.Context(), "g1", "subject 27")
			if err != nil || len(res.Files) != 500 {
				b.Fatalf("%d %v", len(res.Files), err)
			}
		}
	})
	b.Run("allFilesTag", func(b *testing.B) {
		for b.Loop() {
			res, err := s.Query(b.Context(), Input{Text: "scene"})
			if err != nil || res.Total != 100000 {
				b.Fatalf("%d %v", res.Total, err)
			}
		}
	})
}
