// Package httpx holds JSON helpers and the API error type shared by all handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Error is an API error, rendered as the error object described in packages/protocol/openapi.yaml.
type Error struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// E builds an Error.
func E(status int, code, msg string) *Error { return &Error{Status: status, Code: code, Message: msg} }

// With attaches details.
func (e *Error) With(k string, v any) *Error {
	c := *e
	c.Details = map[string]any{}
	for kk, vv := range e.Details {
		c.Details[kk] = vv
	}
	c.Details[k] = v
	return &c
}

// Common errors.
var (
	ErrNotFound        = E(404, "NOT_FOUND", "resource not found")
	ErrForbidden       = E(403, "FORBIDDEN", "not allowed")
	ErrUnauthenticated = E(401, "UNAUTHENTICATED", "authentication required")
	ErrInternal        = E(500, "INTERNAL", "internal error")
)

// Invalid returns a VALIDATION_FAILED error for a field.
func Invalid(field, msg string) *Error {
	return E(400, "VALIDATION_FAILED", msg).With("field", field)
}

// WriteJSON writes v as JSON.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// WriteError renders e with the request id.
func WriteError(w http.ResponseWriter, e *Error, requestID string) {
	body := map[string]any{"code": e.Code, "message": e.Message, "request_id": requestID}
	if e.Details != nil {
		body["details"] = e.Details
	}
	WriteJSON(w, e.Status, map[string]any{"error": body})
}

// Decode reads a JSON body into v, rejecting unknown fields and oversized bodies.
func Decode(w http.ResponseWriter, r *http.Request, v any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return E(413, "BODY_TOO_LARGE", "request body too large")
		}
		if errors.Is(err, io.EOF) {
			return Invalid("body", "body must not be empty")
		}
		return E(400, "VALIDATION_FAILED", "invalid JSON body: "+err.Error())
	}
	if dec.More() {
		return E(400, "VALIDATION_FAILED", "unexpected data after JSON body")
	}
	return nil
}
