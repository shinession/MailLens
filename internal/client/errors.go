package client

import (
	"errors"
	"net"
)

// CodedError is an error the window says in its own words (in the language of the window): its code names the text,
// and the English text is the fallback and what the log says.
type CodedError struct {
	Code string
	Err  error
}

func (e *CodedError) Error() string { return e.Err.Error() }
func (e *CodedError) Unwrap() error { return e.Err }

func coded(code, text string) error { return &CodedError{Code: code, Err: errors.New(text)} }

// errorCode is the code of an error for the window: "" when it has none (the window then shows its text, which for an
// answer of the page is already in the language of the window).
func errorCode(err error) string {
	var ce *CodedError
	var me *MailError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &ce):
		return ce.Code
	case errors.As(err, &me):
		return me.Code
	case errors.Is(err, ErrNotAllowed):
		return "not_allowed"
	case errors.Is(err, ErrSignedOut):
		return "signed_out"
	case errors.Is(err, ErrOff):
		return "clients_off"
	case errors.As(err, &ne):
		return "unreachable"
	}
	return ""
}
