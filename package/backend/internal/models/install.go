package models

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"prism/internal/platform"
	"prism/internal/tasks"
)

const manifestName = "manifest.json"

type receipt struct {
	Source   string            `json:"source"`
	Hashes   map[string]string `json:"sha256"`
	GitBlobs map[string]string `json:"gitBlobs,omitempty"`
}

func checkManifest(dir string, spec Spec) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	f, err := root.Open(manifestName)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	var rec receipt
	if err != nil || json.Unmarshal(data, &rec) != nil || rec.Source == "" || len(spec.Files) == 0 || len(rec.Hashes) != len(spec.Files) {
		return false
	}
	for _, file := range spec.Files {
		h := rec.Hashes[file.Path]
		digest, err := hex.DecodeString(h)
		if err != nil || len(digest) != sha256.Size || (file.SHA256 != "" && !strings.EqualFold(h, file.SHA256)) {
			return false
		}
		if file.GitBlob != "" && rec.GitBlobs[file.Path] != file.GitBlob {
			return false
		}
		st, err := root.Lstat(filepath.FromSlash(file.Path))
		if err != nil || !st.Mode().IsRegular() || st.Size() != file.Size {
			return false
		}
	}
	return true
}

type downloadedFile struct {
	file   File
	sha256 string
	blob   string
}

// Delete releases the model and removes its installation and interrupted
// staging files. Selection is retained in the gallery, as with redownload.
func (s *Service) Delete(id string) error {
	spec, ok := s.byID[id]
	if !ok {
		return ErrUnknown
	}
	s.mu.Lock()
	if s.closed || s.jobs[id] != nil || s.deleting[id] {
		s.mu.Unlock()
		return ErrConflict
	}
	s.deleting[id] = true
	s.publishLocked()
	s.invalidateSelectedLocked(spec)
	s.mu.Unlock()

	root, err := os.OpenRoot(s.opts.Directory)
	if err == nil {
		err = s.removeFiles(context.Background(), root, spec)
		root.Close()
	} else if errors.Is(err, os.ErrNotExist) {
		s.unloadModel(spec)
		err = nil
	}
	ready := err != nil && checkManifest(filepath.Join(s.opts.Directory, id), spec)
	s.mu.Lock()
	delete(s.deleting, id)
	s.installed[id] = ready
	s.publishLocked()
	if ready {
		s.invalidateSelectedLocked(spec)
	}
	s.mu.Unlock()
	return err
}

func (s *Service) unloadModel(spec Spec) {
	slot := s.slots[spec.Kind]
	slot.Lock()
	defer slot.Unlock()
	if slot.loaded != nil && slot.loaded.id == spec.ID {
		slot.unload()
	}
}

func (s *Service) removeFiles(ctx context.Context, root *os.Root, spec Spec) error {
	s.unloadModel(spec)
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.Join(root.RemoveAll(spec.ID), root.RemoveAll(spec.ID+".partial"))
}

func (s *Service) install(ctx context.Context, spec Spec, source string, redownload bool, job *downloading, p *tasks.Progress) error {
	if len(spec.Files) == 0 {
		return tasks.Failure{Code: "checksum"}
	}
	if err := os.MkdirAll(s.opts.Directory, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.opts.Directory)
	if err != nil {
		return err
	}
	defer root.Close()
	if redownload {
		if err := s.removeFiles(ctx, root, spec); err != nil {
			s.mu.Lock()
			s.installed[spec.ID] = checkManifest(filepath.Join(s.opts.Directory, spec.ID), spec)
			s.mu.Unlock()
			return err
		}
		s.mu.Lock()
		s.installed[spec.ID] = false
		s.mu.Unlock()
	}

	stage := spec.ID + ".partial"
	if err := root.RemoveAll(stage); err != nil {
		return err
	}
	if err := root.Mkdir(stage, 0755); err != nil {
		return err
	}
	defer root.RemoveAll(stage)
	files := make([]downloadedFile, 0, len(spec.Files))
	var processed int64
	s.report(job, p, "downloading", 0)
	for _, file := range spec.Files {
		if !fs.ValidPath(file.Path) || !filepath.IsLocal(filepath.FromSlash(file.Path)) || file.Size < 0 || (file.SHA256 == "" && file.GitBlob == "") {
			return tasks.Failure{Code: "checksum"}
		}
		address, err := url.JoinPath(source, file.Path)
		if err != nil {
			return err
		}
		entry, err := s.fetch(ctx, root, stage, file, address, func(n int) {
			processed += int64(n)
			s.report(job, p, "downloading", processed)
		})
		if err != nil {
			return err
		}
		files = append(files, entry)
	}

	s.report(job, p, "verifying", processed)
	rec := receipt{Source: source, Hashes: map[string]string{}, GitBlobs: map[string]string{}}
	for _, entry := range files {
		file := entry.file
		if (file.SHA256 != "" && !strings.EqualFold(entry.sha256, file.SHA256)) ||
			(file.GitBlob != "" && !strings.EqualFold(entry.blob, file.GitBlob)) {
			return fmt.Errorf("%s: %w", file.Path, tasks.Failure{Code: "checksum"})
		}
		path := filepath.Join(stage, filepath.FromSlash(file.Path))
		if err := platform.RenameWithin(root, path+".partial", path); err != nil {
			return err
		}
		rec.Hashes[file.Path] = entry.sha256
		if file.GitBlob != "" {
			rec.GitBlobs[file.Path] = entry.blob
		}
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err = root.WriteFile(filepath.Join(stage, manifestName), data, 0644); err != nil {
		return err
	}
	if err := p.BeginCommit(); err != nil {
		return err
	}
	if !redownload {
		// An incomplete installation is replaced only after its replacement
		// has passed verification.
		if err := root.RemoveAll(spec.ID); err != nil {
			return err
		}
	}
	return platform.RenameWithin(root, stage, spec.ID)
}

func (s *Service) fetch(ctx context.Context, root *os.Root, stage string, file File, address string, advance func(int)) (downloadedFile, error) {
	result := downloadedFile{file: file}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return result, err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return result, fmt.Errorf("%w: %v", tasks.Failure{Code: "network", URL: address}, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return result, tasks.Failure{Code: "network", URL: address, Status: res.StatusCode}
	}
	path := filepath.Join(stage, filepath.FromSlash(file.Path))
	if err := root.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return result, err
	}
	out, err := root.OpenFile(path+".partial", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return result, err
	}
	sum := sha256.New()
	w := io.MultiWriter(out, sum)
	var blob hash.Hash
	if file.GitBlob != "" {
		blob = sha1.New()
		fmt.Fprintf(blob, "blob %d\x00", file.Size)
		w = io.MultiWriter(w, blob)
	}
	n, copyErr := copyArtifact(io.LimitReader(res.Body, file.Size+1), w, advance, address)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return result, err
	}
	if n != file.Size {
		return result, tasks.Failure{Code: "checksum"}
	}
	result.sha256 = hex.EncodeToString(sum.Sum(nil))
	if blob != nil {
		result.blob = hex.EncodeToString(blob.Sum(nil))
	}
	return result, nil
}

// Distinguish a broken HTTP response from a local write failure.
func copyArtifact(r io.Reader, w io.Writer, advance func(int), address string) (int64, error) {
	buf := make([]byte, 128*1024)
	var total int64
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return total, err
			}
			total += int64(n)
			advance(n)
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, fmt.Errorf("%w: %v", tasks.Failure{Code: "network", URL: address}, readErr)
		}
	}
}
