package fsbrowse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid folder name or path")
	ErrNotFound = errors.New("folder not found or unreadable")
	ErrConflict = errors.New("name already exists")
)

type Location struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
type Locations struct {
	Roots  []Location `json:"roots"`
	Common []Location `json:"common"`
}
type Folder struct {
	Location
	HasDatabase bool `json:"hasDatabase"`
}
type File struct {
	Location
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
}
type Listing struct {
	Path    string   `json:"path"`
	Parent  *string  `json:"parent"`
	Folders []Folder `json:"folders"`
	Files   []File   `json:"files"`
}

func Roots(ctx context.Context) (Locations, error) {
	if err := ctx.Err(); err != nil {
		return Locations{}, err
	}
	roots, candidates, err := systemLocations()
	if err != nil {
		return Locations{}, fmt.Errorf("discover file system roots: %w", err)
	}
	result := Locations{Roots: roots, Common: []Location{}}
	for _, loc := range candidates {
		if err := ctx.Err(); err != nil {
			return Locations{}, err
		}
		if stat, err := os.Stat(loc.Path); err == nil && stat.IsDir() {
			result.Common = append(result.Common, loc)
		}
	}
	return result, nil
}

func directory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", ErrInvalid
	}
	path, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	stat, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	if !stat.IsDir() {
		return "", ErrNotFound
	}
	return path, nil
}

func List(ctx context.Context, path string, accept []string) (Listing, error) {
	if err := ctx.Err(); err != nil {
		return Listing{}, err
	}
	path, err := directory(path)
	if err != nil {
		return Listing{}, err
	}
	handle, err := os.Open(path)
	if err != nil {
		return Listing{}, fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	defer handle.Close()
	entries, err := handle.ReadDir(-1)
	if err != nil {
		return Listing{}, fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	res := Listing{Path: path, Folders: []Folder{}, Files: []File{}}
	if parent := filepath.Dir(path); parent != path {
		res.Parent = &parent
	}
	exts := map[string]bool{}
	for _, ext := range accept {
		ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
		if ext != "" {
			exts["."+ext] = true
		}
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return Listing{}, err
		}
		loc := Location{entry.Name(), filepath.Join(path, entry.Name())}
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			target, err := os.Stat(loc.Path)
			if err != nil {
				continue
			}
			isDir = target.IsDir()
		}
		if isDir {
			db, err := os.Stat(filepath.Join(loc.Path, "prism.db"))
			res.Folders = append(res.Folders, Folder{loc, err == nil && db.Mode().IsRegular()})
			continue
		}
		if exts[strings.ToLower(filepath.Ext(entry.Name()))] {
			info, err := os.Stat(loc.Path)
			if err == nil && info.Mode().IsRegular() {
				res.Files = append(res.Files, File{loc, info.Size(), info.ModTime().Local()})
			}
		}
	}
	slices.SortFunc(res.Folders, func(a, b Folder) int { return naturalOrder(a.Name, b.Name) })
	slices.SortFunc(res.Files, func(a, b File) int {
		if cmp := b.ModifiedAt.Compare(a.ModifiedAt); cmp != 0 {
			return cmp
		}
		return naturalOrder(a.Name, b.Name)
	})
	return res, nil
}

func Create(ctx context.Context, parent, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name = cleanName(name)
	if name == "" || !filepath.IsLocal(name) {
		return "", ErrInvalid
	}
	parent, err := directory(parent)
	if err != nil {
		return "", err
	}
	path := filepath.Join(parent, name)
	if err := os.Mkdir(path, 0755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrConflict
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return "", fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		return "", fmt.Errorf("create folder: %w", err)
	}
	return path, nil
}
