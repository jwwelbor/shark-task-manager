package services

// A parking step grants no exit that the step the entity was parked from lacks.

import "errors"

// ErrParkingExitNotAllowed reports an unforced exit from a parking step to a
// status the parked-from step cannot reach.
var ErrParkingExitNotAllowed = errors.New("parking exit not allowed")
