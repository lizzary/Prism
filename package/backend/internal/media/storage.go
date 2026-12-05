// Package media probes media, builds shared previews and places gallery originals.
package media

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"prism/internal/platform"
	"prism/internal/store"
)

// ContentHash prefixes the samples with an eight-byte big-endian length.
func ContentHash(source io.ReaderAt, size int64) (string, error) {
	if size < 0 {
		return "", errors.New("invalid file size")
	}
	hash := sha256.New()
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(size))
	hash.Write(length[:])
	const block int64 = 64 << 10
	if size <= 16*block {
		if _, err := io.CopyN(hash, io.NewSectionReader(source, 0, size), size); err != nil {
			return "", err
		}
	} else {
		span := size - block
		for i := int64(0); i < 16; i++ {
			start := span/15*i + span%15*i/15
			if _, err := io.CopyN(hash, io.NewSectionReader(source, start, block), block); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func StoredName(name, ext string, number int) string {
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	bad := "<>:\"/\\|?*"
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		if strings.ContainsRune(bad, r) {
			return r + 0xfee0
		}
		return r
	}, name)
	stem := strings.TrimRight(strings.TrimSuffix(name, filepath.Ext(name)), ". ")
	if stem == "" {
		stem = "file"
	}
	first, rest, hasDot := strings.Cut(stem, ".")
	key := strings.ToUpper(strings.TrimRight(first, " "))
	reserved := key == "CON" || key == "AUX" || key == "PRN" || key == "NUL" || key == "CONIN$" || key == "CONOUT$"
	for _, prefix := range []string{"COM", "LPT"} {
		suffix, ok := strings.CutPrefix(key, prefix)
		if ok && len([]rune(suffix)) == 1 && strings.Contains("123456789¹²³", suffix) {
			reserved = true
		}
	}
	if reserved {
		stem = first + "_"
		if hasDot {
			stem += "." + rest
		}
	}
	suffix := "." + strings.ToLower(strings.TrimPrefix(ext, "."))
	if number > 0 {
		suffix = "(" + strconv.Itoa(number) + ")" + suffix
	}
	runes := []rune(stem)
	for len(runes) > 0 {
		full := string(runes) + suffix
		if len(runes)+len([]rune(suffix)) <= 180 && len(utf16.Encode([]rune(full)))+len(PartialSuffix) <= 255 && (runtime.GOOS == "windows" || len(full)+len(PartialSuffix) <= 255) {
			return full
		}
		excess := max(1, len(runes)+len([]rune(suffix))-180)
		runes = runes[:max(0, len(runes)-excess)]
	}
	return "file" + suffix
}

const PartialSuffix = ".prism-partial"

func component(value string) bool {
	return filepath.IsLocal(value) && value != "." && !strings.ContainsAny(value, "/\\:")
}

func originalDir(root, group string, create bool) (*os.Root, error) {
	if !component(group) {
		return nil, fs.ErrInvalid
	}
	library, err := os.OpenRoot(filepath.Join(root, "library", "groups"))
	if err != nil {
		return nil, err
	}
	defer library.Close()
	path := filepath.Join(group, "files")
	if create {
		if err = library.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{group, path} {
		st, err := library.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid media directory %q", name)
		}
	}
	return library.OpenRoot(path)
}

func OpenOriginal(root, group, name string) (*os.File, error) {
	if !component(name) {
		return nil, fs.ErrInvalid
	}
	dir, err := originalDir(root, group, false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return dir.Open(name)
}

// Stage creates a durable sibling. Its caller serializes changes to the target
// name through commit and Finish. An unexpected existing partial needs recovery.
func Stage(ctx context.Context, root, group, name, source string) (err error) {
	if !component(name) {
		return fs.ErrInvalid
	}
	dir, err := originalDir(root, group, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Upload and import receivers own their synced staging files on this
	// volume. Reserve the partial name exclusively, then move the bytes.
	if filepath.Dir(source) == filepath.Join(root, "temp") && strings.HasPrefix(filepath.Base(source), "ingest-") {
		if err := ctx.Err(); err != nil {
			return err
		}
		gallery, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer gallery.Close()
		partial := name + PartialSuffix
		placeholder, err := dir.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err = placeholder.Close(); err == nil {
			err = platform.RenameWithin(gallery, filepath.Join("temp", filepath.Base(source)), filepath.Join("library", "groups", group, "files", partial))
		}
		if err != nil {
			return errors.Join(err, dir.Remove(partial))
		}
		return nil
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dir.OpenFile(name+PartialSuffix, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, out.Close())
		if err != nil {
			err = errors.Join(err, dir.Remove(name+PartialSuffix))
		}
	}()
	if _, err = io.Copy(out, contextReader{ctx, in}); err != nil {
		return err
	}
	return out.Sync()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func Finish(root, group, name string) error {
	if !component(name) {
		return fs.ErrInvalid
	}
	dir, err := originalDir(root, group, false)
	if err != nil {
		return err
	}
	defer dir.Close()
	return platform.RenameWithin(dir, name+PartialSuffix, name)
}
func Discard(root, group, name string) error {
	if !component(name) {
		return fs.ErrInvalid
	}
	dir, err := originalDir(root, group, false)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Remove(name + PartialSuffix)
}

// Recover compares each partial with the committed record before completing a
// rename. Unknown user files and symlinks are left alone.
func Recover(ctx context.Context, root string, db *store.Store) error {
	groupsPath := filepath.Join(root, "library", "groups")
	groups, err := os.ReadDir(groupsPath)
	if err != nil {
		return err
	}
	for _, g := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !g.IsDir() {
			continue
		}
		dir, err := originalDir(root, g.Name(), false)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		err = recoverGroup(ctx, db, dir, g.Name())
		dir.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func recoverGroup(ctx context.Context, db *store.Store, dir *os.Root, group string) error {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, ok := strings.CutSuffix(entry.Name(), PartialSuffix)
		if !ok || !component(name) || !entry.Type().IsRegular() {
			continue
		}
		var expected string
		var size int64
		err = db.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, "SELECT content_hash,size FROM files WHERE group_id=? AND stored_name=?", group, name).Scan(&expected, &size)
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		match := false
		if err == nil {
			st, err := entry.Info()
			if err != nil {
				return err
			}
			if st.Size() == size {
				f, err := dir.Open(entry.Name())
				if err != nil {
					return err
				}
				digest, err := ContentHash(f, size)
				f.Close()
				if err != nil {
					return err
				}
				match = digest == expected
			}
		}
		if match {
			err = platform.RenameWithin(dir, entry.Name(), name)
		} else {
			err = dir.Remove(entry.Name())
		}
		if err != nil {
			return err
		}
	}
	return nil
}
