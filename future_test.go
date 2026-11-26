package future

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestFuture_Result(t *testing.T) {
	promise := func(ctx context.Context) (int, error) {
		select {
		case <-time.After(500 * time.Millisecond):
			return 1, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	tests := []struct {
		name        string
		ctxTimeout  time.Duration
		f           *Future[int]
		want        int
		wantErr     bool
		expectedErr error
	}{
		{name: "1 - initial context with timeout, future without timeout",
			ctxTimeout:  100 * time.Millisecond,
			f:           New(context.Background(), promise, 0, true),
			wantErr:     true,
			expectedErr: context.DeadlineExceeded,
		},
		{name: "2 - initial context with timeout, future with longer timeout",
			ctxTimeout:  100 * time.Millisecond,
			f:           New(context.Background(), promise, 300*time.Millisecond, true),
			wantErr:     true,
			expectedErr: context.DeadlineExceeded,
		},
		{name: "3 - initial context with longer timeout, future with timeout",
			ctxTimeout:  300 * time.Millisecond,
			f:           New(context.Background(), promise, 100*time.Millisecond, true),
			wantErr:     true,
			expectedErr: ErrPromiseTimeout,
		},
		{name: "4 - initial context without timeout, future with timeout",
			f:           New(context.Background(), promise, 100*time.Millisecond, true),
			wantErr:     true,
			expectedErr: ErrPromiseTimeout,
		},
		{name: "5 - initial context without timeout, future without timeout",
			f:    New(context.Background(), promise, 0, true),
			want: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.ctxTimeout > 0 {
				ctx, cancel := context.WithTimeout(tt.f.ctx, tt.ctxTimeout)
				defer cancel()
				tt.f.ctx = ctx
			}
			got, err := tt.f.Result()
			if (err != nil) != tt.wantErr {
				t.Errorf("Future.Result() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr {
				if err != tt.expectedErr {
					t.Errorf("Future.Result() error = %v, expectedErr %v", err, tt.expectedErr)
				}
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Future.Result() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFuture_Result_Eager(t *testing.T) {
	promise := func(ctx context.Context) (int, error) {
		select {
		case <-time.After(500 * time.Millisecond):
			return 1, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	t.Run("1 - initial context with timeout, future without timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := New(ctx, promise, 0, false).Result()
		if err != context.DeadlineExceeded {
			t.Errorf("got %v, want DeadlineExceeded", err)
		}
	})
	t.Run("2 - initial context with timeout, future with longer timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := New(ctx, promise, 300*time.Millisecond, false).Result()
		if err != context.DeadlineExceeded {
			t.Errorf("got %v, want DeadlineExceeded", err)
		}
	})
	t.Run("3 - initial context with longer timeout, future with timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		_, err := New(ctx, promise, 100*time.Millisecond, false).Result()
		if err != ErrPromiseTimeout {
			t.Errorf("got %v, want ErrPromiseTimeout", err)
		}
	})
	t.Run("4 - initial context without timeout, future with timeout", func(t *testing.T) {
		_, err := New(context.Background(), promise, 100*time.Millisecond, false).Result()
		if err != ErrPromiseTimeout {
			t.Errorf("got %v, want ErrPromiseTimeout", err)
		}
	})
	t.Run("5 - initial context without timeout, future without timeout", func(t *testing.T) {
		got, err := New(context.Background(), promise, 0, false).Result()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if got != 1 {
			t.Errorf("got %d, want 1", got)
		}
	})
}

func TestFuture_Result_Concurrent(t *testing.T) {
	promise := func(_ context.Context) (int, error) {
		time.Sleep(100 * time.Millisecond)
		return 42, nil
	}
	f := New(context.Background(), promise, 0, false)
	const n = 10
	got := make([]int, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := range n {
		go func() {
			defer wg.Done()
			got[i], errs[i] = f.Result()
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Errorf("goroutine %d: unexpected error: %v", i, errs[i])
		}
		if got[i] != 42 {
			t.Errorf("goroutine %d: got %d, want 42", i, got[i])
		}
	}
}

func TestFuture_Result_AlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, timeout := range []time.Duration{time.Hour, time.Nanosecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			for range 32 {
				called := make(chan struct{})
				f := New(ctx, func(context.Context) (int, error) {
					close(called)
					return 42, nil
				}, timeout, true)
				if got, err := f.Result(); got != 0 || err != context.Canceled {
					t.Fatalf("Result() = (%d, %v), want (0, context.Canceled)", got, err)
				}
				<-called
			}
		})
	}
}

func TestFuture_Result_RepeatsLazyPanic(t *testing.T) {
	calls := 0
	f := New(context.Background(), func(context.Context) (int, error) {
		calls++
		panic("promise failed")
	}, 0, true)
	for i := range 2 {
		func() {
			defer func() {
				if got := recover(); got != "promise failed" {
					t.Errorf("call %d recovered %v, want promise failed", i+1, got)
				}
			}()
			f.Result()
		}()
	}
	if calls != 1 {
		t.Errorf("promise called %d times, want 1", calls)
	}
}

func TestFuture_Depleted(t *testing.T) {
	release := make(chan struct{})
	f := New(context.Background(), func(context.Context) (int, error) {
		<-release
		return 42, nil
	}, 0, false)
	if f.Depleted() {
		t.Error("Depleted() was true before the promise could return")
	}
	close(release)
	f.Result()
	if !f.Depleted() {
		t.Error("Depleted() was false after Result returned")
	}
}

func TestFuture_DepletedAtTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout = time.Second
		f := New(context.Background(), func(ctx context.Context) (int, error) {
			<-ctx.Done()
			return 42, nil
		}, timeout, false)
		synctest.Wait()
		time.Sleep(timeout - time.Nanosecond)
		if f.Depleted() {
			t.Error("Depleted() was true before the timeout")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if !f.Depleted() {
			t.Error("Depleted() was false after the timeout")
		}
		if got, err := f.Result(); got != 0 || err != ErrPromiseTimeout {
			t.Errorf("Result() = (%d, %v), want (0, ErrPromiseTimeout)", got, err)
		}
	})
}
