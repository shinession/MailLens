//go:build !windows

package client

import "errors"

// The client runs on Windows only (it reads Outlook): elsewhere nothing can be protected, so nothing is kept.

func protect([]byte) ([]byte, error) { return nil, errors.New("the client runs on Windows only") }

func unprotect([]byte) ([]byte, error) { return nil, errors.New("the client runs on Windows only") }
