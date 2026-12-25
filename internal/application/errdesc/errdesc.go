// Package errdesc renders an error for logs and spans without the values it
// quotes: Postgres, JSON and timestamp errors echo the offending input, which
// is caller- or producer-controlled and may be personal data (ADR 0016).
package errdesc

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"
)

// Describe returns err's text with every quoting cause replaced by a value-free
// description; the wrapping context is kept. "" for a nil error.
func Describe(err error) string {
	if err == nil {
		return ""
	}
	safe, cause := classify(err)
	if cause == nil {
		return err.Error()
	}
	text := err.Error()
	if strings.Contains(text, cause.Error()) {
		return strings.Replace(text, cause.Error(), safe, 1)
	}
	return safe
}

// classify finds the quoting cause in err's chain and its replacement.
func classify(err error) (string, error) {
	var reasoned interface {
		error
		LogReason() string
	}
	if errors.As(err, &reasoned) {
		return reasoned.LogReason(), reasoned
	}
	var pg interface {
		error
		SQLState() string
	}
	if errors.As(err, &pg) {
		return "database error (SQLSTATE " + pg.SQLState() + ")", pg
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return "invalid JSON", syntax
	}
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		// Value is "number 1e9" for numbers: keep the JSON kind only.
		kind, _, _ := strings.Cut(mismatch.Value, " ")
		return "JSON field " + mismatch.Field + " cannot hold a " + kind, mismatch
	}
	var stamp *time.ParseError
	if errors.As(err, &stamp) {
		return "invalid timestamp", stamp
	}
	return "", nil
}

// Decode says why data does not decode into the type of dst, naming fields and
// JSON kinds only. It decodes into a fresh value; dst is not written.
func Decode(data []byte, dst any) string {
	err := json.Unmarshal(data, reflect.New(reflect.TypeOf(dst).Elem()).Interface())
	if safe, cause := classify(err); cause != nil {
		return safe
	}
	return "data could not be decoded"
}
