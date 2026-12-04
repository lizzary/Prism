package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// dailyLog changes files on the first write of the local day. Only dated
// Prism log files are eligible for retention cleanup.
type dailyLog struct {
	mu       sync.Mutex
	dir, day string
	file     *os.File
}

func openLog(home string) (*dailyLog, error) {
	l := &dailyLog{dir: filepath.Join(home, "logs")}
	if err := os.MkdirAll(l.dir, 0700); err != nil {
		return nil, err
	}
	if err := l.rotate(time.Now()); err != nil {
		return nil, errors.Join(err, l.Close())
	}
	return l, nil
}
func (l *dailyLog) rotate(now time.Time) error {
	day := now.Format(time.DateOnly)
	if day == l.day {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(l.dir, day+".log"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	if l.file != nil {
		err = l.file.Close()
	}
	l.file, l.day = f, day
	entries, listErr := os.ReadDir(l.dir)
	cutoff := now.AddDate(0, 0, -13).Format(time.DateOnly)
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".log")
		if !ok || !entry.Type().IsRegular() || name >= cutoff {
			continue
		}
		if _, parseErr := time.Parse(time.DateOnly, name); parseErr == nil {
			err = errors.Join(err, os.Remove(filepath.Join(l.dir, entry.Name())))
		}
	}
	return errors.Join(err, listErr)
}
func (l *dailyLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.rotate(time.Now()); err != nil {
		return 0, err
	}
	return l.file.Write(b)
}
func (l *dailyLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	return l.file.Close()
}
