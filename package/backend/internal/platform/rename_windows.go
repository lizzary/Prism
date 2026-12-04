//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RenameWithin uses MoveFileEx (via os.Rename). Some Windows filesystems
// reject handle-relative renames even though they support atomic replacement
// by pathname. Pin both directory chains without delete sharing and reject
// reparse points before passing the verified paths to Windows.
func RenameWithin(root *os.Root, old, new string) error {
	if !filepath.IsLocal(old) || !filepath.IsLocal(new) {
		return os.ErrInvalid
	}
	base, err := filepath.Abs(root.Name())
	if err != nil {
		return err
	}
	pinned := map[string]windows.Handle{}
	defer func() {
		for _, h := range pinned {
			windows.CloseHandle(h)
		}
	}()
	pin := func(path string) error {
		if _, ok := pinned[path]; ok {
			return nil
		}
		name, err := windows.UTF16PtrFromString(extendedPath(path))
		if err != nil {
			return err
		}
		h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return &os.PathError{Op: "open directory for rename", Path: path, Err: err}
		}
		pinned[path] = h
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(h, &info); err != nil {
			return err
		}
		if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("unsafe media directory %s", path)
		}
		return nil
	}
	if err := pin(base); err != nil {
		return err
	}
	rootInfo, err := root.Stat(".")
	if err != nil {
		return err
	}
	baseInfo, err := os.Stat(base)
	if err != nil {
		return err
	}
	if !os.SameFile(rootInfo, baseInfo) {
		return fmt.Errorf("gallery directory changed: %s", base)
	}
	for _, rel := range []string{old, new} {
		if rel == "." || strings.Contains(rel, ":") {
			return os.ErrInvalid
		}
		dir := base
		for _, part := range strings.Split(filepath.Dir(rel), string(filepath.Separator)) {
			if part == "." {
				continue
			}
			dir = filepath.Join(dir, part)
			if err := pin(dir); err != nil {
				return err
			}
		}
	}
	source, target := filepath.Join(base, old), filepath.Join(base, new)
	err = os.Rename(source, target)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return err
	}
	// Allow an existing reader of the destination to keep its old file object.
	// MoveFileEx does not request this POSIX replacement behavior.
	if e := replaceOpenFile(source, target); e != nil {
		return errors.Join(err, e)
	}
	return nil
}

func replaceOpenFile(source, target string) error {
	from, err := windows.UTF16PtrFromString(extendedPath(source))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(from, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	to, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	to = to[:len(to)-1]
	// FILE_RENAME_INFO ends with a variable-length UTF-16 filename.
	type renameInfo struct {
		Flags  uint32
		Root   windows.Handle
		Length uint32
		Name   uint16
	}
	size := int(unsafe.Offsetof(renameInfo{}.Name)) + 2*len(to)
	buf := make([]byte, max(size, int(unsafe.Sizeof(renameInfo{}))))
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.Length = uint32(len(to) * 2)
	copy(unsafe.Slice(&info.Name, len(to)), to)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, &buf[0], uint32(len(buf)))
}

// These direct Win32 calls bypass os's automatic long-path conversion. The
// input is already absolute and clean, including for UNC destinations.
func extendedPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}
