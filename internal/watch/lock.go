package watch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// Locked says that a live process watches a pull request.
type Locked struct {
	PID int
	URL string
}

func (l *Locked) Error() string { return fmt.Sprintf("process %d already watches %s", l.PID, l.URL) }

// Lock keeps a second run of this session away from a pull request. A lock of
// a process that is gone is ignored, so a killed run blocks nothing.
func (s Store) Lock(url string) (release func(), err error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	path := s.path(url) + ".lock"
	for attempt := 0; ; attempt++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, err = f.WriteString(strconv.Itoa(os.Getpid()))
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			return func() { _ = os.Remove(path) }, err
		}
		if !errors.Is(err, fs.ErrExist) || attempt > 0 {
			return nil, err
		}
		data, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(string(data)); err == nil && alive(pid) {
			return nil, &Locked{PID: pid, URL: url}
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
}

// alive sends no signal. EPERM means that the process is there.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
