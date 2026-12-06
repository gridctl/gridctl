package mcp

import (
	"context"
	"errors"

	"github.com/gridctl/gridctl/pkg/logging"
)

type diagnosticCallError struct {
	message string
	cause   error
}

func (e diagnosticCallError) Error() string { return e.message }
func (e diagnosticCallError) Unwrap() error { return e.cause }

func sanitizedCallError(err error) error {
	message := logging.RedactString(err.Error())
	if message == err.Error() {
		return err
	}
	var cause error
	if errors.Is(err, context.Canceled) {
		cause = context.Canceled
	} else if errors.Is(err, context.DeadlineExceeded) {
		cause = context.DeadlineExceeded
	}
	return diagnosticCallError{message: message, cause: cause}
}
