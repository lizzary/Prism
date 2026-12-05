package snapshots

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/oklog/ulid/v2"

	"prism/internal/media"
	"prism/internal/platform"
	"prism/internal/tasks"
)

// Archives contain only regular files. Media and manifests use Git blob
// hashes, so the same bytes occur only once across all selected snapshots.
type archiveEntry struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	Mode string `json:"mode"`
}
type archiveSnapshot struct {
	Metadata
	Tree []archiveEntry `json:"tree"`
}
type archiveIndex struct {
	Version   int               `json:"version"`
	Snapshots []archiveSnapshot `json:"snapshots"`
}
type archiveReader struct {
	file    *os.File
	info    fs.FileInfo
	index   archiveIndex
	objects map[string]*zip.File
}
type invalidArchive string

func (e invalidArchive) Error() string { return string(e) }
func (invalidArchive) Code() string    { return "invalid" }

func validArchivePath(p string) bool {
	if p == "gallery.json" {
		return true
	}
	parts := strings.Split(p, "/")
	if len(parts) < 3 || parts[0] != "groups" || !fs.ValidPath(p) {
		return false
	}
	for _, part := range parts {
		if !safeComponent(part) {
			return false
		}
	}
	return len(parts) == 3 && (parts[2] == "group.json" || parts[2] == "files.jsonl") ||
		len(parts) == 4 && parts[2] == "files"
}
func openArchive(path string) (_ *archiveReader, err error) {
	if !filepath.IsAbs(path) {
		return nil, invalidArchive("Expected an absolute archive path")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, invalidArchive("Expected a regular archive file")
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return nil, invalidArchive("Invalid snapshot ZIP")
	}
	a := &archiveReader{file: f, info: info, objects: map[string]*zip.File{}}
	var header *zip.File
	for _, entry := range z.File {
		if entry.Method != zip.Store || !entry.Mode().IsRegular() || entry.UncompressedSize64 != entry.CompressedSize64 || entry.CompressedSize64 > uint64(info.Size()) {
			return nil, invalidArchive("Unexpected ZIP entry type")
		}
		if entry.Name == "snapshots.json" && header == nil {
			header = entry
			continue
		}
		hash, ok := strings.CutPrefix(entry.Name, "objects/")
		if !ok || !hexValue(hash, 40) || a.objects[hash] != nil {
			return nil, invalidArchive("Invalid or duplicate archive object")
		}
		a.objects[hash] = entry
	}
	if header == nil {
		return nil, invalidArchive("Missing snapshot index")
	}
	r, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err = json.UnmarshalRead(r, &a.index); err != nil {
		return nil, invalidArchive("Invalid snapshot index")
	}
	if a.index.Version != 1 || len(a.index.Snapshots) == 0 {
		return nil, invalidArchive("Unsupported or empty snapshot archive")
	}
	ids := map[string]bool{}
	used := map[string]bool{}
	for i := range a.index.Snapshots {
		s := &a.index.Snapshots[i]
		suffix, ok := strings.CutPrefix(s.ID, "s_")
		_, idErr := ulid.ParseStrict(suffix)
		at, timeErr := time.Parse(time.RFC3339Nano, s.CreatedAt)
		if !ok || idErr != nil || suffix != strings.ToLower(suffix) || ids[s.ID] || timeErr != nil {
			return nil, invalidArchive("Invalid snapshot metadata")
		}
		ids[s.ID] = true
		s.CreatedAt = at.UTC().Format(time.RFC3339Nano)
		paths := map[string]bool{}
		for _, e := range s.Tree {
			if e.Mode != "100644" || !validArchivePath(e.Path) || paths[e.Path] || a.objects[e.Hash] == nil {
				return nil, invalidArchive("Invalid snapshot tree entry")
			}
			paths[e.Path] = true
			used[e.Hash] = true
		}
		if !paths["gallery.json"] {
			return nil, invalidArchive("Missing gallery manifest")
		}
	}
	if len(used) != len(a.objects) {
		return nil, invalidArchive("Archive contains unreferenced objects")
	}
	slices.SortFunc(a.index.Snapshots, func(a, b archiveSnapshot) int {
		if a.CreatedAt == b.CreatedAt {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(strings.TrimSuffix(a.CreatedAt, "Z"), strings.TrimSuffix(b.CreatedAt, "Z"))
	})
	return a, nil
}
func (s *Service) Inspect(ctx context.Context, path string) (any, error) {
	a, err := openArchive(path)
	if err != nil {
		return nil, err
	}
	defer a.file.Close()
	list := []map[string]any{}
	err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		for _, item := range a.index.Snapshots {
			var present bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM snapshots WHERE id=? AND hidden=0)", item.ID).Scan(&present); err != nil {
				return err
			}
			list = append(list, map[string]any{"id": item.ID, "name": item.Name, "createdAt": item.CreatedAt, "present": present})
		}
		return nil
	})
	return map[string]any{"ok": true, "path": path, "name": a.info.Name(), "size": a.info.Size(), "modifiedAt": a.info.ModTime(), "snapshots": list}, err
}

func (s *Service) exportIndex(ctx context.Context, repo *git.Repository, ids []string) (archiveIndex, map[string]bool, error) {
	index := archiveIndex{Version: 1}
	objects := map[string]bool{}
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			var snap archiveSnapshot
			var commit string
			if err := tx.QueryRowContext(ctx, "SELECT id,coalesce(name,''),created_at,source,commit_hash FROM snapshots WHERE id=? AND hidden=0", id).Scan(&snap.ID, &snap.Name, &snap.CreatedAt, &snap.Source, &commit); err != nil {
				return err
			}
			paths, err := treeFiles(repo, commit)
			if err != nil {
				return err
			}
			for _, path := range slices.Sorted(maps.Keys(paths)) {
				hash := paths[path]
				snap.Tree = append(snap.Tree, archiveEntry{path, hash, "100644"})
				objects[hash] = true
			}
			index.Snapshots = append(index.Snapshots, snap)
		}
		return nil
	})
	return index, objects, err
}

func (s *Service) Export(ctx context.Context, ids []string, dir string, p *tasks.Progress) (_ any, err error) {
	unlock, err := s.session.Shared(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	repo, err := openRepo(filepath.Join(s.session.Path, "history"), false)
	if err != nil {
		return nil, err
	}
	index, objects, err := s.exportIndex(ctx, repo, ids)
	if err != nil {
		return nil, err
	}
	base := "Prism-snapshots-" + time.Now().Format("2006-01-02")
	var file *os.File
	for n := 1; ; n++ {
		name := base + ".prsnap"
		if n > 1 {
			name = fmt.Sprintf("%s (%d).prsnap", base, n)
		}
		file, err = os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	z := zip.NewWriter(file)
	header, err := z.CreateHeader(&zip.FileHeader{Name: "snapshots.json", Method: zip.Store})
	if err != nil {
		return nil, err
	}
	if err = json.MarshalWrite(header, index); err != nil {
		return nil, err
	}
	for i, hash := range slices.Sorted(maps.Keys(objects)) {
		dst, err := z.CreateHeader(&zip.FileHeader{Name: "objects/" + hash, Method: zip.Store})
		if err != nil {
			return nil, err
		}
		r, _, err := readBlob(repo, hash)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(dst, checkedReader{ctx, r})
		if err = errors.Join(err, r.Close()); err != nil {
			return nil, err
		}
		p.Report("packing", int64(i+1), int64(len(objects)))
	}
	if err = p.BeginCommit(); err != nil {
		return nil, err
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	return map[string]any{"count": len(index.Snapshots), "path": file.Name(), "file": map[string]string{"name": filepath.Base(file.Name()), "path": file.Name()}}, nil
}

func (s *Service) Import(ctx context.Context, path string, p *tasks.Progress) (any, error) {
	unlock, err := s.session.Shared(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	a, err := openArchive(path)
	if err != nil {
		return nil, err
	}
	defer a.file.Close()
	history := filepath.Join(s.session.Path, "history")
	if _, err := finishCleanup(ctx, s.session); err != nil {
		return nil, err
	}
	// Build the first imported history privately. A canceled or invalid archive
	// leaves the empty gallery without a repository or unreachable blobs.
	directory := history
	if _, err := os.Lstat(history); errors.Is(err, os.ErrNotExist) {
		directory, err = os.MkdirTemp(filepath.Join(s.session.Path, "temp"), "import-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(directory)
	} else if err != nil {
		return nil, err
	}
	repo, err := openRepo(directory, true)
	if err != nil {
		return nil, err
	}
	defer s.invalidate()
	// Never extract member names. Only the calculated hash addresses a blob.
	p.Report("importing", 0, int64(len(a.objects)))
	for i, hash := range slices.Sorted(maps.Keys(a.objects)) {
		e := a.objects[hash]
		r, err := e.Open()
		if err != nil {
			return nil, err
		}
		var actual string
		size := int64(e.UncompressedSize64)
		if repo.Storer.HasEncodedObject(plumbing.NewHash(hash)) == nil {
			h := sha1.New()
			fmt.Fprintf(h, "blob %d%c", size, 0)
			_, err = io.Copy(h, checkedReader{ctx, r})
			actual = hex.EncodeToString(h.Sum(nil))
		} else {
			actual, err = writeBlob(ctx, directory, r, size)
		}
		if err = errors.Join(err, r.Close()); err != nil {
			return nil, err
		}
		if actual != hash {
			return nil, invalidArchive("Archive object hash mismatch")
		}
		p.Report("importing", int64(i+1), int64(len(a.objects)))
	}
	// Validate every manifest before publishing any snapshot on the timeline.
	verified := map[string]string{}
	for _, snap := range a.index.Snapshots {
		paths := snap.paths()
		m, err := readManifest(repo, paths)
		if err != nil {
			return nil, err
		}
		if err = validateManifest(m, paths); err != nil {
			return nil, err
		}
		for _, doc := range m.Files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			hash := paths[mediaPath(doc)]
			entry := a.objects[hash]
			if entry.UncompressedSize64 != uint64(doc.Size) {
				return nil, invalidArchive("Media size differs from manifest")
			}
			if verified[hash] != doc.ContentHash {
				offset, err := entry.DataOffset()
				if err != nil {
					return nil, err
				}
				contentHash, err := media.ContentHash(io.NewSectionReader(a.file, offset, doc.Size), doc.Size)
				if err != nil {
					return nil, err
				}
				if contentHash != doc.ContentHash {
					return nil, invalidArchive("Media hash differs from manifest")
				}
				verified[hash] = contentHash
			}
		}
	}
	if err = p.BeginCommit(); err != nil {
		return nil, err
	}
	added, skipped := 0, 0
	err = s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		for _, snap := range a.index.Snapshots {
			var hidden bool
			err := tx.QueryRowContext(ctx, "SELECT hidden FROM snapshots WHERE id=?", snap.ID).Scan(&hidden)
			if err == nil {
				if hidden {
					if _, err = tx.ExecContext(ctx, "UPDATE snapshots SET hidden=0 WHERE id=?", snap.ID); err != nil {
						return err
					}
					added++
				} else {
					skipped++
				}
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err := importSnapshot(ctx, tx, repo, snap); err != nil {
				return err
			}
			added++
		}
		if directory != history {
			root, err := os.OpenRoot(s.session.Path)
			if err != nil {
				return err
			}
			defer root.Close()
			return platform.RenameWithin(root, filepath.Join("temp", filepath.Base(directory)), "history")
		}
		return nil
	})
	if err != nil {
		return nil, errors.Join(err, Reconcile(context.WithoutCancel(ctx), s.session))
	}
	return map[string]int{"added": added, "skipped": skipped}, err
}

func (s archiveSnapshot) paths() map[string]string {
	paths := make(map[string]string, len(s.Tree))
	for _, e := range s.Tree {
		paths[e.Path] = e.Hash
	}
	return paths
}
func importSnapshot(ctx context.Context, tx *sql.Tx, repo *git.Repository, snap archiveSnapshot) error {
	var priorID, priorHash string
	var before *Manifest
	var priorPaths map[string]string
	err := tx.QueryRowContext(ctx, "SELECT id,commit_hash FROM snapshots WHERE hidden=0 AND (rtrim(created_at,'Z'),id)<(?,?) ORDER BY rtrim(created_at,'Z') DESC,id DESC LIMIT 1", strings.TrimSuffix(snap.CreatedAt, "Z"), snap.ID).Scan(&priorID, &priorHash)
	if err == nil {
		priorPaths, err = treeFiles(repo, priorHash)
		if err != nil {
			return err
		}
		before, err = readManifest(repo, priorPaths)
		if err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	paths := snap.paths()
	after, err := readManifest(repo, paths)
	if err != nil {
		return err
	}
	snap.Source = "imported"
	hash, err := commitTree(repo, paths, snap.Metadata, "")
	if err != nil {
		return err
	}
	if err = setRef(repo, snap.ID, hash); err != nil {
		return err
	}
	return recordSnapshot(ctx, tx, snap.Metadata, hash, priorID, before, after, changedTreePaths(priorPaths, paths))
}
