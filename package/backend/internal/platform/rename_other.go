//go:build !windows

package platform

import "os"

func RenameWithin(root *os.Root, old, new string) error { return root.Rename(old, new) }
