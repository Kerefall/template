package trip

import "errors"

var (
	ErrTripNotFound  = errors.New("trip not found")
	ErrTripCompleted = errors.New("trip already completed")
	ErrDriverBusy    = errors.New("driver already has an active trip")
	// ErrIdempotencyConflict - ключ идемпотентности уже использован для другой поездки.
	ErrIdempotencyConflict = errors.New("idempotency key was used with a different request")
)

// ValidationError - нарушено правило модели. Несёт поле и причину,
// чтобы транспорт мог показать клиенту, что именно исправить.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return e.Field + " " + e.Reason
}
