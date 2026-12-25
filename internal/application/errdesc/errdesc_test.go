package errdesc_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/returns-processing/internal/application/errdesc"
)

type fakePgError struct{}

func (fakePgError) Error() string    { return `ERROR: invalid input "jane@example.com"` }
func (fakePgError) SQLState() string { return "22P02" }

func TestDescribeDropsQuotedValues(t *testing.T) {
	var v struct {
		N int `json:"n"`
	}
	_, stamp := time.Parse(time.RFC3339, "jane@example.com")
	for name, err := range map[string]error{
		"postgres": fakePgError{},
		"number":   json.Unmarshal([]byte(`{"n":123456.5}`), &v),
		"time":     stamp,
	} {
		got := errdesc.Describe(fmt.Errorf("save: %w", err))
		if strings.Contains(got, "jane") || strings.Contains(got, "123456") || !strings.HasPrefix(got, "save: ") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := errdesc.Describe(errors.New("broker down")); got != "broker down" {
		t.Errorf("plain error rewritten: %q", got)
	}
	if got := errdesc.Describe(nil); got != "" {
		t.Errorf("nil: %q", got)
	}
}

func TestDecodeNamesFieldAndKindOnly(t *testing.T) {
	var v struct {
		N int `json:"n"`
	}
	got := errdesc.Decode([]byte(`{"n":"jane@example.com"}`), &v)
	if got != "JSON field n cannot hold a string" {
		t.Errorf("got %q", got)
	}
}
