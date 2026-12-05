// Command synthgallery builds a disposable performance fixture with real JPEG originals.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"log"
	"os"
	"path/filepath"
	"time"

	"prism/internal/library"
	"prism/internal/media"
)

func main() {
	dir := flag.String("out", "", "new gallery directory (must not exist)")
	count := flag.Int("files", 100000, "number of JPEGs to create")
	flag.Parse()
	if *dir == "" || *count < 1 {
		flag.Usage()
		os.Exit(2)
	}
	path, err := filepath.Abs(*dir)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		log.Fatal(err)
	}
	if err := generate(context.Background(), path, *count); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d files in %s\n", *count, path)
}

func generate(ctx context.Context, path string, count int) (err error) {
	s, err := library.Open(ctx, path, 4)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := s.Close(ctx); err == nil {
			err = closeErr
		}
	}()
	return s.Store.Write(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		const groupSize = 50000
		for offset := 0; offset < count; offset += groupSize {
			id := fmt.Sprintf("g_%03d", offset/groupSize+1)
			config := "cfg_" + id
			if _, err := tx.ExecContext(ctx, "INSERT INTO groups(id,name,created_at,position) VALUES(?,?,?,?)", id, "Gallery "+id, now, offset/groupSize); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO color_configs VALUES(?,?,?,0)", config, id, "Colors"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE groups SET active_config_id=? WHERE id=?", config, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `WITH RECURSIVE colors(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM colors WHERE n<149)
				INSERT INTO color_groups SELECT ?||'_'||n,?,'Color '||n,printf('#%06x',n*71347),n FROM colors`, config, config); err != nil {
				return err
			}
			if err := generateFiles(ctx, tx, s.Path, id, offset, min(groupSize, count-offset), now); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO file_colors SELECT seq,'cfg_'||group_id,'cfg_'||group_id||'_'||(seq%150) FROM files;
			INSERT INTO file_user_tags SELECT seq,'subject '||(seq%100),'subject '||(seq%100),0 FROM files;
			INSERT INTO fts_names(rowid,search_name) SELECT seq,search_name FROM files;`)
		return err
	})
}

func generateFiles(ctx context.Context, tx *sql.Tx, root, id string, offset, count int, now string) error {
	dir := filepath.Join(root, "library", "groups", id, "files")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Keep the fixture small on disk. Each group deduplicates to one preview.
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: uint8(offset / 50000), A: 255})
		}
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, img, nil); err != nil {
		return err
	}
	hash, err := media.ContentHash(bytes.NewReader(jpegData.Bytes()), int64(jpegData.Len()))
	if err != nil {
		return err
	}
	for i := offset + 1; i <= offset+count; i++ {
		name := fmt.Sprintf("image_%06d.jpg", i)
		if err := os.WriteFile(filepath.Join(dir, name), jpegData.Bytes(), 0600); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `WITH RECURSIVE nums(n) AS (VALUES(?) UNION ALL SELECT n+1 FROM nums WHERE n<?)
		INSERT INTO files(seq,id,group_id,name,stored_name,search_name,ext,kind,width,height,size,content_hash,tone,created_at,imported_at)
		SELECT n,printf('f_%06d',n),?,printf('image_%06d',n),printf('image_%06d.jpg',n),printf('image %06d.jpg',n),
		'jpg','image',64,64,?,?,'#808060',?,? FROM nums`, offset+1, offset+count, id, jpegData.Len(), hash, now, now)
	return err
}
