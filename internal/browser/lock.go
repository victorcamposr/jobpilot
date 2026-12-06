package browser

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/go-rod/rod/lib/proto"
)

// ErrLocked is returned when another jobpilot browser is running.
var ErrLocked = errors.New("another jobpilot browser is running")

// Lock is an exclusive lock file holding the owner's pid.
type Lock struct{ path string }

// AcquireLock creates the lock file. A lock left by a process that no longer
// runs is taken over.
func AcquireLock(path string) (*Lock, error) {
	for range 2 {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, werr := fmt.Fprintf(f, "%d\n", os.Getpid())
			cerr := f.Close()
			if werr != nil || cerr != nil {
				os.Remove(path)
				return nil, errors.Join(werr, cerr)
			}
			return &Lock{path: path}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		data, rerr := os.ReadFile(path)
		pid, perr := strconv.Atoi(strings.TrimSpace(string(data)))
		if rerr == nil && perr == nil && pid > 0 && processAlive(pid) {
			return nil, fmt.Errorf("%w (pid %d, lock %s)", ErrLocked, pid, path)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%w (lock %s)", ErrLocked, path)
}

// Release removes the lock file.
func (l *Lock) Release() {
	if l != nil {
		os.Remove(l.path)
	}
}

func protoTarget() proto.TargetCreateTarget {
	return proto.TargetCreateTarget{URL: "about:blank", NewWindow: true, Background: true}
}
