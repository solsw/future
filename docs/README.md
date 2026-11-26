# Package future

[![Go Reference](https://pkg.go.dev/badge/github.com/solsw/future.svg)](https://pkg.go.dev/github.com/solsw/future/v2)
[![GitHub](https://img.shields.io/badge/github--green?logo=github)](https://github.com/solsw/future)

Package **future** contains a generic implementation of
[explicit](https://en.wikipedia.org/wiki/Futures_and_promises#Implicit_vs._explicit)
[future](https://en.wikipedia.org/wiki/Futures_and_promises).

A `Future[Result]` runs a function (the *promise*) once when evaluation starts.
Any number of goroutines can call `Result()` to share its value and error.

Inspired by *Cloud Native Go* by Matthew A. Titmus.

## Installation

```sh
go get github.com/solsw/future/v2
```

```go
import "github.com/solsw/future/v2"
```

## API

### New

```go
func New[Result any](
    ctx context.Context,
    promise func(context.Context) (Result, error),
    timeout time.Duration,
    lazy bool,
) *Future[Result]
```

`lazy` controls when evaluation starts. A positive `timeout` limits how long
the future waits, starting when evaluation begins.

| Mode | When evaluation starts | Where `promise` runs |
| --- | --- | --- |
| Eager (`lazy == false`) | At construction | In a background goroutine |
| Lazy, `timeout <= 0` | On the first `Result()` call | In that caller's goroutine |
| Lazy, `timeout > 0` | On the first `Result()` call | In a background goroutine |

### Result

```go
func (f *Future[Result]) Result() (Result, error)
```

`Result()` waits for the outcome. Concurrent and subsequent calls receive
the same stored value and error.

If a lazy promise runs in the caller's goroutine and panics, every call to
`Result` panics with the same value. A panic that escapes a background promise
terminates the program under Go's usual panic rules.

### Depleted

```go
func (f *Future[Result]) Depleted() bool
```

`Depleted()` reports whether the future has finished. It becomes true when
the future accepts a result, cancellation, or timeout, or when a lazy promise
panics in the caller's goroutine. Before the first `Result()` call on a lazy
future, `Depleted()` returns false and leaves the promise unstarted.

### ErrPromiseTimeout

```go
var ErrPromiseTimeout = errors.New("promise timeout")
```

`Result()` returns this sentinel when the future's own timeout wins.

## Usage

### Eager evaluation

Use eager evaluation to overlap a computation with other work.

```go
package main

import (
    "context"
    "fmt"
    "time"

    "github.com/solsw/future/v2"
)

func main() {
    f := future.New(context.Background(),
        func(ctx context.Context) (int, error) {
            time.Sleep(100 * time.Millisecond) // some long computation
            return 42, nil
        },
        0,     // no timeout
        false, // eager: the promise starts right now
    )

    // do other work here while the promise is running...

    r, err := f.Result() // blocks until the promise completes
    fmt.Println(r, err)  // 42 <nil>
}
```

### Lazy evaluation

The first `Result` call starts the promise. This example uses a zero timeout,
so the promise runs in the calling goroutine.

```go
f := future.New(ctx, promise, 0, true) // nothing happens yet
// ...
r, err := f.Result() // the promise runs here
```

### With timeout

```go
f := future.New(context.Background(),
    func(ctx context.Context) (string, error) {
        select {
        case <-time.After(500 * time.Millisecond):
            return "done", nil
        case <-ctx.Done(): // respect cancellation to not leak the goroutine
            return "", ctx.Err()
        }
    },
    100*time.Millisecond, // the promise is given 100 ms to complete
    false,
)

_, err := f.Result()
fmt.Println(errors.Is(err, future.ErrPromiseTimeout)) // true
```

### Checking readiness with Depleted

```go
if f.Depleted() {
    value, err := f.Result()
    fmt.Println(value, err)
}
```

## Cancellation and timeout semantics

With `timeout <= 0`, the promise receives the original `ctx`. The promise
decides how to handle cancellation, and the future waits for it to finish.

With `timeout > 0`, the promise receives a child context. The future checks
the parent context immediately before storing the outcome.

| Condition at that check | What `Result()` returns |
| --- | --- |
| The parent has been canceled or its deadline has expired | The zero value of the result type and `ctx.Err()` |
| The parent is active and the future selected the promise's result | The value and error returned by the promise |
| The parent is active and the future selected its timeout | The zero value of the result type and `ErrPromiseTimeout` |

If the promise result and timeout are both ready, either can be selected.
The future cancels the child context when it finishes. A promise that is still
running should observe `ctx.Done()` and return to release its goroutine.
