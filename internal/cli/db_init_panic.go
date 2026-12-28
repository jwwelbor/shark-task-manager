package cli

import (
	"errors"
	"fmt"
	"strings"
)

// DBInitPanicError converts a value recovered from a panicking Get*Service()
// accessor's database-init failure into a typed exit-2 error. Every other value
// is re-panicked unchanged.
func DBInitPanicError(recovered any) error {
	msg := fmt.Sprint(recovered)
	if !strings.Contains(msg, "failed to get database") {
		panic(recovered)
	}
	return NewExitError(2, errors.New(msg))
}
