// Package snapshots stores versioned gallery manifests and original media in a bare Git repository.
package snapshots

import (
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/oklog/ulid/v2"

	"prism/internal/platform"
)

type Metadata struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
	Source    string `json:"source"`
}

func uniqueID() string { return strings.ToLower(ulid.Make().String()) }
func openRepo(path string, create bool) (*git.Repository, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && create {
		if err = os.Mkdir(path, 0700); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("invalid history directory: %s", path)
	}
	st := filesystem.NewStorageWithOptions(osfs.New(path), cache.NewObjectLRUDefault(), filesystem.Options{LargeObjectThreshold: 64 << 10})
	r, err := git.Open(st, nil)
	if errors.Is(err, git.ErrRepositoryNotExists) && create {
		return git.Init(st, nil)
	}
	return r, err
}

type checkedReader struct {
	ctx context.Context
	r   io.Reader
}

func (r checkedReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// Git hashes the uncompressed header and payload. The same bytes pass through
// the compressor, so even multi-gigabyte objects require one fixed copy buffer.
func writeBlob(ctx context.Context, repoPath string, r io.Reader, size int64) (string, error) {
	if size < 0 {
		return "", errors.New("invalid blob size")
	}
	root, err := os.OpenRoot(repoPath)
	if err != nil {
		return "", err
	}
	defer root.Close()
	temp, err := root.OpenFile("objects/tmp-"+uniqueID(), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	name := "objects/" + filepath.Base(temp.Name())
	defer root.Remove(name)
	defer temp.Close()
	z, err := zlib.NewWriterLevel(temp, zlib.BestSpeed)
	if err != nil {
		return "", err
	}
	h := sha1.New()
	w := io.MultiWriter(z, h)
	_, err = fmt.Fprintf(w, "blob %d\x00", size)
	if err == nil {
		var n int64
		n, err = io.Copy(w, checkedReader{ctx, r})
		if err == nil && n != size {
			err = fmt.Errorf("blob size %d, expected %d", n, size)
		}
	}
	if err = errors.Join(err, z.Close(), temp.Close()); err != nil {
		return "", err
	}
	hash := hex.EncodeToString(h.Sum(nil))
	dir := "objects/" + hash[:2]
	dest := dir + "/" + hash[2:]
	if err = root.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if _, err = root.Stat(dest); err == nil {
		return hash, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err = platform.RenameWithin(root, filepath.FromSlash(name), filepath.FromSlash(dest)); err != nil {
		return "", err
	}
	return hash, nil
}
func readBlob(repo *git.Repository, hash string) (io.ReadCloser, int64, error) {
	obj, err := repo.Storer.EncodedObject(plumbing.BlobObject, plumbing.NewHash(hash))
	if err != nil {
		return nil, 0, err
	}
	r, err := obj.Reader()
	return r, obj.Size(), err
}
func treeFiles(repo *git.Repository, commitHash string) (map[string]string, error) {
	paths := make(map[string]string)
	if commitHash == "" {
		return paths, nil
	}
	commit, err := repo.CommitObject(plumbing.NewHash(commitHash))
	if err != nil {
		return nil, err
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	// Propagate missing subtrees: treating an unreadable directory as an
	// exhausted iterator could turn corruption into deletions during restore.
	var walk func(*object.Tree, string, int) error
	walk = func(t *object.Tree, prefix string, depth int) error {
		seen := make(map[string]bool, len(t.Entries))
		for _, e := range t.Entries {
			if !pathPart(e.Name) || seen[e.Name] {
				return fmt.Errorf("invalid snapshot entry %q", prefix+e.Name)
			}
			seen[e.Name] = true
			path := prefix + e.Name
			switch e.Mode {
			case filemode.Regular:
				paths[path] = e.Hash.String()
			case filemode.Dir:
				if depth >= 3 {
					return fmt.Errorf("invalid nested snapshot directory %q", path)
				}
				child, err := repo.TreeObject(e.Hash)
				if err != nil {
					return err
				}
				if err = walk(child, path+"/", depth+1); err != nil {
					return err
				}
			default:
				return fmt.Errorf("invalid snapshot entry %q", path)
			}
		}
		return nil
	}
	err = walk(tree, "", 0)
	return paths, err
}

type treeNode struct {
	files []object.TreeEntry
	dirs  map[string]*treeNode
}

func (n *treeNode) save(repo *git.Repository) (plumbing.Hash, error) {
	for dir, child := range n.dirs {
		hash, err := child.save(repo)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		n.files = append(n.files, object.TreeEntry{Name: dir, Mode: filemode.Dir, Hash: hash})
	}
	sort.Sort(object.TreeEntrySorter(n.files))
	tree := object.Tree{Entries: n.files}
	obj := repo.Storer.NewEncodedObject()
	if err := tree.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(obj)
}
func commitTree(repo *git.Repository, paths map[string]string, meta Metadata, parentHash string) (string, error) {
	root := &treeNode{}
	for path, hash := range paths {
		parts := strings.Split(path, "/")
		n := root
		for _, dir := range parts[:len(parts)-1] {
			if n.dirs == nil {
				n.dirs = make(map[string]*treeNode)
			}
			if n.dirs[dir] == nil {
				n.dirs[dir] = &treeNode{}
			}
			n = n.dirs[dir]
		}
		n.files = append(n.files, object.TreeEntry{Name: parts[len(parts)-1], Mode: filemode.Regular, Hash: plumbing.NewHash(hash)})
	}
	tree, err := root.save(repo)
	if err != nil {
		return "", err
	}
	at, err := time.Parse(time.RFC3339Nano, meta.CreatedAt)
	if err != nil {
		return "", err
	}
	sig := object.Signature{Name: "Prism", Email: "prism@localhost", When: at}
	msg, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	commit := object.Commit{Author: sig, Committer: sig, Message: meta.Name + "\n\n" + string(msg) + "\n", TreeHash: tree}
	if parentHash != "" {
		commit.ParentHashes = []plumbing.Hash{plumbing.NewHash(parentHash)}
	}
	obj := repo.Storer.NewEncodedObject()
	if err = commit.Encode(obj); err != nil {
		return "", err
	}
	hash, err := repo.Storer.SetEncodedObject(obj)
	return hash.String(), err
}
func setRef(repo *git.Repository, id, hash string) error {
	name := plumbing.ReferenceName("refs/prism/snapshots/" + id)
	if err := name.Validate(); err != nil {
		return err
	}
	return repo.Storer.SetReference(plumbing.NewHashReference(name, plumbing.NewHash(hash)))
}
func setHead(repo *git.Repository, hash string) error {
	return repo.Storer.SetReference(plumbing.NewHashReference(plumbing.HEAD, plumbing.NewHash(hash)))
}
