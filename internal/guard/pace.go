package guard

import (
	"context"
	"math/rand/v2"
	"time"
)

// Pacer waits human-like random intervals between actions.
type Pacer struct {
	cfg   Pacing
	rnd   *rand.Rand
	sleep func(context.Context, time.Duration) error
}

// NewPacer returns a pacer for the given settings.
func NewPacer(p Pacing) *Pacer {
	return &Pacer{cfg: p, rnd: rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0x6a6f62)), sleep: Sleep}
}

// NoPacing returns a pacer that never waits (tests).
func NoPacing() *Pacer {
	return &Pacer{rnd: rand.New(rand.NewPCG(1, 2)), sleep: func(context.Context, time.Duration) error { return nil }}
}

// Sleep waits d or until ctx is done.
func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (p *Pacer) pick(r Range, unit time.Duration) time.Duration {
	if r.Max <= r.Min {
		return time.Duration(r.Min) * unit
	}
	return time.Duration(r.Min+p.rnd.IntN(r.Max-r.Min+1)) * unit
}

// KeystrokeDelay returns the wait before the next key.
func (p *Pacer) KeystrokeDelay() time.Duration { return p.pick(p.cfg.KeystrokeMS, time.Millisecond) }

// Keystroke waits between two keys.
func (p *Pacer) Keystroke(ctx context.Context) error { return p.sleep(ctx, p.KeystrokeDelay()) }

// Field waits between two form fields.
func (p *Pacer) Field(ctx context.Context) error {
	return p.sleep(ctx, p.pick(p.cfg.BetweenFieldsMS, time.Millisecond))
}

// ApplicationDelay returns the gap between two applications.
func (p *Pacer) ApplicationDelay() time.Duration {
	return p.pick(p.cfg.BetweenApplicationsS, time.Second)
}

// Application waits between two applications.
func (p *Pacer) Application(ctx context.Context) error { return p.sleep(ctx, p.ApplicationDelay()) }
