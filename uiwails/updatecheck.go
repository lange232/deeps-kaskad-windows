package uiwails

import (
	"context"
	"errors"
	"sync"

	"deepskaskad/windows/version"
)

// updateCheckCall is one in-flight GitHub request shared by the startup and
// manual checks.
type updateCheckCall struct {
	done   chan struct{}
	update version.Update
	err    error
}

// updateCheckGroup sends at most one update request at a time. Callers that
// arrive while a request is in flight wait for its result instead of asking
// GitHub again. If the shared request was cancelled, a caller whose own
// request is still alive retries once as the leader: a closed About window
// must not hide the startup result.
type updateCheckGroup struct {
	mu   sync.Mutex
	call *updateCheckCall
	// waiting counts callers blocked on the shared result. Production code
	// never reads it; only updatecheck_test.go does, to wait for a waiter
	// instead of sleeping.
	waiting int
}

func (group *updateCheckGroup) do(ctx context.Context, check func(context.Context) (version.Update, error)) (version.Update, error) {
	for attempt := 0; ; attempt++ {
		// A caller that has already given up must not become the leader and
		// cancel a fresh request for everybody else.
		if err := ctx.Err(); err != nil {
			return version.Update{}, err
		}

		group.mu.Lock()
		call := group.call
		leader := call == nil
		if leader {
			call = &updateCheckCall{done: make(chan struct{})}
			group.call = call
		} else {
			group.waiting++
		}
		group.mu.Unlock()

		if !leader {
			var (
				update  version.Update
				err     error
				settled bool
			)
			select {
			case <-call.done:
				update, err, settled = call.update, call.err, true
			case <-ctx.Done():
				err = ctx.Err()
			}
			group.mu.Lock()
			group.waiting--
			group.mu.Unlock()
			if !settled {
				return version.Update{}, err
			}
			if attempt == 0 && ctx.Err() == nil &&
				(errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
				continue
			}
			return update, err
		}

		update, err := check(ctx)
		// Publish the result and retire the call in one critical section:
		// otherwise a waiter retrying after cancellation can observe the
		// finished call and return its cancellation instead of retrying.
		group.mu.Lock()
		call.update, call.err = update, err
		close(call.done)
		if group.call == call {
			group.call = nil
		}
		group.mu.Unlock()
		return update, err
	}
}
