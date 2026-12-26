package errdesc

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestDescribeNeverQuotesURLJSONOrNumberValues(t *testing.T) {
	var n struct{ A int }
	_, numErr := strconv.Atoi("s3cret")
	for name, err := range map[string]error{
		"url":       &url.Error{Op: "Get", URL: "http://s3cret@host/x?email=s3cret", Err: errors.New("refused")},
		"json type": json.Unmarshal([]byte(`{"a":"s3cret"}`), &n),
		"number":    numErr,
	} {
		got := Describe(fmt.Errorf("call: %w", err))
		if strings.Contains(got, "s3cret") || !strings.HasPrefix(got, "call: ") {
			t.Errorf("%s: Describe = %q", name, got)
		}
	}
}
