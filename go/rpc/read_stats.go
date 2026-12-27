package rpc

import (
	"context"
	"errors"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
)

// ReadStats uses low-cardinality labels. No target, key, trace, or upstream
// error text is included. Shared means this caller joined an in-flight read.
type ReadStats struct {
	Operation string
	Outcome   string
	Duration  time.Duration
	Shared    bool
}

// ReadHook is called synchronously. Keep the hook short and concurrency-safe.
type ReadHook func(ReadStats)

// WithReadHook returns a shallow copy for the typed inventory methods. The
// underlying Kitex connection pool remains shared.
func (r *Reader) WithReadHook(h ReadHook) *Reader {
	if r == nil {
		return nil
	}
	return &Reader{client: r.client, onRead: h}
}

func (h ReadHook) finish(operation string, start time.Time, shared bool, err error) {
	if h == nil {
		return
	}
	h(ReadStats{Operation: operation, Outcome: ReadOutcome(err), Duration: time.Since(start), Shared: shared})
}

// ReadOutcome is the stable diagnostic category used by ReadHook. Use
// errors.Is / Code for program logic. Unknown transport errors stay opaque.
func ReadOutcome(err error) string {
	err = Classify(err)
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrInvalidCredential), errors.Is(err, kubuddy.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, kubuddy.ErrForbidden):
		return "forbidden"
	case errors.Is(err, kubuddy.ErrBadRequest):
		return "bad_request"
	case errors.Is(err, kubuddy.ErrNotFound):
		return "not_found"
	case errors.Is(err, kubuddy.ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrInvalidResponse), errors.Is(err, ErrInvalidObservation):
		return "incomplete"
	case errors.Is(err, kubuddy.ErrServer):
		return "server"
	default:
		return "transport"
	}
}
