package api_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/experimental/api"
)

var errTransient = errors.New("transient")

// retryTransient retries errTransient with a negligible delay.
func retryTransient() api.Option {
	return api.WithRetrier(func() api.Retrier {
		return api.RetryOn(api.BackoffPolicy{Initial: time.Nanosecond}, func(err error) bool {
			return errors.Is(err, errTransient)
		})
	})
}

type limiterFunc func(context.Context) error

func (f limiterFunc) Wait(ctx context.Context) error { return f(ctx) }

func TestExecute_retriesWithRetryOn(t *testing.T) {
	calls := 0
	call := func(ctx context.Context) error {
		calls++
		if calls == 1 {
			return errTransient
		}
		return nil
	}

	if err := api.Execute(context.Background(), call, retryTransient()); err != nil {
		t.Fatalf("Execute(): got error %v, want nil", err)
	}
	if calls != 2 {
		t.Errorf("Execute(): got %d calls, want 2", calls)
	}
}

func TestExecute_waitsForLimiter(t *testing.T) {
	waits := 0
	limiter := limiterFunc(func(ctx context.Context) error {
		waits++
		return nil
	})
	call := func(ctx context.Context) error { return nil }

	if err := api.Execute(context.Background(), call, api.WithLimiter(limiter)); err != nil {
		t.Fatalf("Execute(): got error %v, want nil", err)
	}
	if waits != 1 {
		t.Errorf("Execute(): got %d limiter waits, want 1", waits)
	}
}

func TestExecute_appliesTimeout(t *testing.T) {
	hasDeadline := false
	call := func(ctx context.Context) error {
		_, hasDeadline = ctx.Deadline()
		return nil
	}

	if err := api.Execute(context.Background(), call, api.WithTimeout(time.Minute)); err != nil {
		t.Fatalf("Execute(): got error %v, want nil", err)
	}
	if !hasDeadline {
		t.Errorf("Execute(): call context has no deadline, want one")
	}
}

func TestExecuteWithResult_forwardsOptions(t *testing.T) {
	calls := 0
	op := func(ctx context.Context) (int, error) {
		calls++
		if calls == 1 {
			return 0, errTransient
		}
		return 42, nil
	}

	got, err := api.ExecuteWithResult(context.Background(), op, retryTransient())
	if err != nil {
		t.Fatalf("ExecuteWithResult(): got error %v, want nil", err)
	}
	if got != 42 {
		t.Errorf("ExecuteWithResult(): got %d, want 42", got)
	}
}
