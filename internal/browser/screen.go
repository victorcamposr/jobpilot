package browser

// Rect is a window or screen rectangle in screen pixels.
type Rect struct{ Left, Top, Right, Bottom int }

// Overlaps reports whether two rectangles share at least one pixel.
func (r Rect) Overlaps(o Rect) bool {
	return r.Left < o.Right && o.Left < r.Right && r.Top < o.Bottom && o.Top < r.Bottom
}

// OnScreen returns the visible windows of the browser that overlap a
// monitor. Off-screen it must be empty. Only Windows can tell; elsewhere it
// returns an error.
func (b *Browser) OnScreen() ([]Rect, error) {
	all, err := windowsOf(b.PID())
	if err != nil {
		return nil, err
	}
	scr := screen()
	var out []Rect
	for _, r := range all {
		if r.Overlaps(scr) {
			out = append(out, r)
		}
	}
	return out, nil
}

// Windows returns every visible top-level window of the browser.
func (b *Browser) Windows() ([]Rect, error) { return windowsOf(b.PID()) }

// HasFocus reports whether a browser window is the foreground window, where
// the user's key presses would land.
func (b *Browser) HasFocus() bool {
	pid := foregroundPID()
	return pid != 0 && pid == b.PID()
}
