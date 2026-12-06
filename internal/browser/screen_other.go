//go:build !windows

package browser

import "errors"

func screen() Rect { return Rect{} }

func windowsOf(int) ([]Rect, error) {
	return nil, errors.New("window positions are only read on Windows")
}

func foregroundPID() int { return 0 }
