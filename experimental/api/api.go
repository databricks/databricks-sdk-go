// Package api provides utilities to make API calls against the Databricks API.
//
// The package forwards to [ops] so that this SDK and the modular SDK share one
// implementation of the execution loop. Its types are aliases of the [ops]
// types, so values from either package are interchangeable.
package api

import (
	"context"
	"time"

	"github.com/databricks/sdk-go/core/ops"
)

// Call represents a call to a Databricks API.
type Call func(context.Context) error

// Option is an option used by Execute to control the behavior of an API call.
type Option = ops.Option

// Options to control the behavior of an API call.
type Options = ops.Options

// Retrier defines a retry behavior.
type Retrier = ops.Retrier

// BackoffPolicy implements an exponential backoff policy with jitter.
type BackoffPolicy = ops.BackoffPolicy

// Limiter is anything that can wait. It is typically used to implement
// client-side rate limiting. Implementations must be thread-safe.
type Limiter = ops.Limiter

// Execute makes a call to a Databricks API using the given options.
func Execute(ctx context.Context, call Call, opts ...Option) error {
	return ops.Execute(ctx, call, opts...)
}

// ExecuteWithResult returns the result of calling op with the given options.
// In case of error, the zero value of T is returned.
func ExecuteWithResult[T any](ctx context.Context, op func(context.Context) (T, error), opts ...Option) (T, error) {
	return ops.ExecuteWithResult(ctx, op, opts...)
}

// RetryOn returns a Retrier that retries when isRetriable returns true and
// waits between retries according to the given backoff policy.
//
// Important: the retrier has its own copy of the backoff policy which cannot be
// trivially reset by design. Users who need to reset the backoff policy should
// rather create a new retrier.
func RetryOn(bp BackoffPolicy, isRetriable func(error) bool) Retrier {
	return ops.RetryIf(bp, isRetriable)
}

// WithRetrier configures to use the given Retrier provider. If no retrier is
// provided, the API call is not retried.
//
// The provider function must be thread-safe.
func WithRetrier(provider func() Retrier) Option {
	return ops.WithRetrier(provider)
}

// WithTimeout sets the timeout of the whole Call execution, including retries.
// If the context already has a deadline, the earlier of the two applies.
func WithTimeout(t time.Duration) Option {
	return ops.WithTimeout(t)
}

// WithLimiter configures to use the given Limiter. If no limiter is provided,
// the API call is not rate limited.
func WithLimiter(l Limiter) Option {
	return ops.WithLimiter(l)
}
