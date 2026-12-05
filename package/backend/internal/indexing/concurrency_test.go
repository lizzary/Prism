package indexing

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"
)

// Delay the commit of each completed metadata build until its original has
// been edited through a gallery operation. Other builds can still run.
func TestIndexCommitsDuringFileChanges(t *testing.T) {
	for _, workers := range []int{1, 8} {
		t.Run(strconv.Itoa(workers), func(t *testing.T) {
			s, first, group := fixtureWithParallelism(t, workers)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			dest, err := s.gallery.CreateGroup(ctx, "destination")
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			put := func(name string, size int, policy string) (string, error) {
				var buf bytes.Buffer
				if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, size, 2))); err != nil {
					return "", err
				}
				path := filepath.Join(t.TempDir(), "upload.png")
				if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
					return "", err
				}
				m, err := s.media.Prepare(ctx, path, time.Now())
				if err != nil {
					return "", err
				}
				id, _, err := s.gallery.CommitFile(ctx, group, name, path, policy, m)
				return id, err
			}
			ids := []string{first}
			for i := 1; i < 4; i++ {
				id, err := put(fmt.Sprintf("sample%d.png", i), i, "keep")
				if err != nil {
					cancel()
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			jobs, workerCtx := errgroup.WithContext(ctx)
			defer func() { cancel(); _ = jobs.Wait() }()
			type pending struct {
				index   int
				release chan struct{}
			}
			built := make(chan pending)
			for i, id := range ids {
				jobs.Go(func() error {
					var value result
					err := s.scheduler.Unit(workerCtx, func() error {
						var e error
						value, e = s.build(workerCtx, target{id: id}, 2, metadataBuilder, nil, true)
						return e
					})
					if err != nil {
						return err
					}
					if value.failed || value.skip {
						return fmt.Errorf("initial build %d failed or skipped", i)
					}
					slot := pending{i, make(chan struct{})}
					select {
					case built <- slot:
					case <-workerCtx.Done():
						return workerCtx.Err()
					}
					select {
					case <-slot.release:
					case <-workerCtx.Done():
						return workerCtx.Err()
					}
					return s.session.Store.Write(workerCtx, func(tx *sql.Tx) error {
						owner, err := value.commit(workerCtx, tx, 2, time.Now().UTC().Format(time.RFC3339Nano))
						if err != nil {
							return err
						}
						if i == 2 {
							if value.skip || owner != dest.ID {
								return fmt.Errorf("moved file resolved to %q", owner)
							}
						} else if !value.skip {
							return fmt.Errorf("stale result for file %d committed", i)
						}
						return nil
					})
				})
			}
			for range ids {
				var slot pending
				select {
				case slot = <-built:
				case <-workerCtx.Done():
					t.Fatal(jobs.Wait())
				}
				id := ids[slot.index]
				switch slot.index {
				case 0:
					_, err = put("art.png", 20, "overwrite")
				case 1:
					_, err = s.gallery.DeleteFiles(ctx, []string{id})
				case 2:
					err = s.gallery.MoveFiles(ctx, group, dest.ID, []string{id})
				case 3:
					stamp := time.Date(2020, 3, 4, 0, 0, 0, 0, time.UTC)
					err = s.gallery.SetFileMetadata(ctx, group, []string{id}, &stamp, nil)
				}
				close(slot.release)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := jobs.Wait(); err != nil {
				t.Fatal(err)
			}
			if err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
				var count int
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM index_records WHERE kind='metadata'").Scan(&count); err != nil {
					return err
				}
				if count != 1 {
					return fmt.Errorf("%d metadata records after four conflicting edits", count)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
