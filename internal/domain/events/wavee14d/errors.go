package wavee14d

import "errors"

// ErrInvalid marks a request or stored row the compiled tables cannot explain.
var ErrInvalid = errors.New("wavee14d: invalid request")

// ErrRefused marks a request the rules refuse in a state the client can reach.
var ErrRefused = errors.New("wavee14d: refused")
