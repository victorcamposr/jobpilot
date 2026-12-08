package guard

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/victorcamposr/jobpilot/internal/store"
)

// Store is the part of the database the guard uses.
type Store interface {
	ActivePause(ctx context.Context, platform string) (store.Pause, bool, error)
	PausePlatform(ctx context.Context, platform string, until time.Time, reason string) error
	CappedRunsSince(ctx context.Context, platform string, since time.Time) (int, error)
}

// Errors returned by Allow.
var (
	ErrPaused     = errors.New("platform paused")
	ErrCapReached = errors.New("daily cap reached")
)

// Guard decides whether the engine may touch a platform now.
type Guard struct {
	Settings Settings
	Store    Store
	Now      func() time.Time // local time; time.Now when nil
}

func (g *Guard) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Allow returns nil when the platform is not paused and is under its daily
// cap (counted from local midnight).
func (g *Guard) Allow(ctx context.Context, platform string) error {
	p, on, err := g.Store.ActivePause(ctx, platform)
	if err != nil {
		return err
	}
	if on {
		return fmt.Errorf("%s: %w until %s (%s)", platform, ErrPaused, p.Until.Local().Format("2006-01-02 15:04"), p.Reason)
	}
	now := g.now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	n, err := g.Store.CappedRunsSince(ctx, platform, midnight)
	if err != nil {
		return err
	}
	if limit := g.Settings.Cap(platform); n >= limit {
		return fmt.Errorf("%s: %w (%d of %d today)", platform, ErrCapReached, n, limit)
	}
	return nil
}

// Trip pauses the platform after a challenge.
func (g *Guard) Trip(ctx context.Context, platform string, c Challenge) (time.Time, error) {
	until := g.now().Add(g.Settings.PauseFor())
	return until, g.Store.PausePlatform(ctx, platform, until, c.Kind+": "+c.Reason)
}
