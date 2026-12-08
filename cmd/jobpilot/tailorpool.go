package main

import (
	"context"
	"sync"
)

// tailorPool tailors the picked jobs on a few goroutines while the run
// applies to them one by one in score order: the LLM call of the next jobs
// overlaps the browser work of the current one. At most `workers` jobs are
// tailored ahead of the one being applied to, so a run cut short by a cap or
// Ctrl+C wastes little.
type tailorPool struct {
	results []chan tailorDone
	ahead   chan struct{}
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// tailorDone is the outcome of one job's tailoring: the summary line, or ""
// when nothing was done (already tailored).
type tailorDone struct {
	line string
	err  error
}

// startTailors runs tailor(i) for i in 0..n-1, in order, on workers
// goroutines. Call wait(i) for each i in order, then stop.
func startTailors(ctx context.Context, n, workers int, tailor func(ctx context.Context, i int) (string, error)) *tailorPool {
	ctx, cancel := context.WithCancel(ctx)
	p := &tailorPool{results: make([]chan tailorDone, n), ahead: make(chan struct{}, max(workers, 1)), cancel: cancel}
	for i := range p.results {
		p.results[i] = make(chan tailorDone, 1)
	}
	jobs := make(chan int)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer close(jobs)
		for i := range n {
			select {
			case p.ahead <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	for range max(workers, 1) {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for i := range jobs {
				line, err := tailor(ctx, i)
				p.results[i] <- tailorDone{line: line, err: err}
			}
		}()
	}
	return p
}

// wait returns job i's tailoring and lets one more job start.
func (p *tailorPool) wait(ctx context.Context, i int) (tailorDone, error) {
	select {
	case d := <-p.results[i]:
		<-p.ahead
		return d, nil
	case <-ctx.Done():
		return tailorDone{}, ctx.Err()
	}
}

// stop cancels the tailoring not done yet and waits for the goroutines.
func (p *tailorPool) stop() {
	p.cancel()
	p.wg.Wait()
}
