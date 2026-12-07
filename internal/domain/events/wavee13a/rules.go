package wavee13a

import "errors"

var (
	// ErrInvalid is a malformed request or table row.
	ErrInvalid = errors.New("wave e13a: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e13a: refused")
)
