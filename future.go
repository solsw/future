package future

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrPromiseTimeout = errors.New("promise timeout")
)

// Future returns the result sometime in the future.
type Future[Result any] struct {
	ctx     context.Context
	promise func(ctx context.Context) (Result, error)
	timeout time.Duration
	start   func()

	wg sync.WaitGroup

	depleted atomic.Bool
	res      Result
	err      error
}

// New creates a new Future:
//   - 'ctx' - initial context (is passed to 'promise' as is if 'timeout' is not provided);
//   - 'promise' produces the Future's result. 'promise' is called exactly once;
//     'promise' must respect 'ctx' cancelling to not leak the goroutine;
//     if 'promise' does not complete before 'timeout' elapses, 'promise' is discarded and ErrPromiseTimeout is returned;
//   - 'timeout' - timeout to wait for 'promise' to complete (pass zero if timeout is not needed);
//     if 'timeout' is provided, new context (that is canceled when 'timeout' elapses)
//     is derived from 'ctx' and passed to 'promise';
//   - if 'lazy', the first Result call starts the promise. With a positive timeout the
//     promise runs in a separate goroutine. Otherwise it runs in that caller's goroutine.
//     An eager Future starts the promise in the background immediately.
func New[Result any](ctx context.Context, promise func(context.Context) (Result, error), timeout time.Duration, lazy bool) *Future[Result] {
	f := Future[Result]{
		ctx:     ctx,
		promise: promise,
		timeout: timeout,
	}
	f.wg.Add(1)
	if lazy {
		f.start = sync.OnceFunc(f.getResult)
	} else {
		go f.getResult()
	}
	return &f
}

func (f *Future[Result]) getResult() {
	defer func() {
		f.depleted.Store(true)
		f.wg.Done()
	}()
	if f.timeout <= 0 {
		f.res, f.err = f.promise(f.ctx)
		return
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	type result struct {
		v   Result
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := f.promise(ctx)
		ch <- result{v, err}
	}()
	var r result
	select {
	case <-f.ctx.Done():
	case <-time.After(f.timeout):
		r.err = ErrPromiseTimeout
	case r = <-ch:
	}
	// Cancellation takes precedence when multiple select cases are ready.
	if err := f.ctx.Err(); err != nil {
		f.err = err
		return
	}
	f.res, f.err = r.v, r.err
}

// Result returns the Future's result or/and error.
//
// If a result or/and an error is not obtained yet, Result blocks until the Future runs to depletion.
// Result is threadsafe.
// If a lazy promise running in the caller's goroutine panics, every call to
// Result panics with the same value.
func (f *Future[Result]) Result() (Result, error) {
	if f.start != nil {
		f.start()
	}
	f.wg.Wait()
	return f.res, f.err
}

// Depleted reports whether the Future has finished, including when a lazy
// promise panics in the caller's goroutine.
func (f *Future[Result]) Depleted() bool {
	return f.depleted.Load()
}
