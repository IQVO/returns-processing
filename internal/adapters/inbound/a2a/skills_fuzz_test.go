package a2a

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/claudioed/returns-processing/internal/adapters/outbound/memory"
	"github.com/claudioed/returns-processing/internal/application/usecases"
)

// fuzzDeps are the read use cases over EMPTY memory repositories: no read can fail, so
// every skill outcome is either an answer or a 400/404 problem, never a 500.
func fuzzDeps() Deps {
	rmas, policies := memory.NewRMAs(), memory.NewPolicies()
	return Deps{
		GetReturn:   &usecases.GetReturn{RMAs: rmas},
		ListByOrder: &usecases.ListReturnsByOrder{RMAs: rmas},
		GetPolicy:   &usecases.GetDispositionPolicy{Policies: policies},
	}
}

// fuzzIDShapeOK is checkID's documented rule restated independently: 1..64 bytes, no
// space, tab, slash or NUL.
func fuzzIDShapeOK(id string) bool {
	return id != "" && len(id) <= maxIDLen && !strings.ContainsAny(id, " \t/\x00")
}

// FuzzRunSkillArguments: any skill name with any argument bytes never panics, and the
// answer is exactly one of a result or a 400/404 problem. Over empty repositories a read
// of a well-shaped id is a 404 (never 200, never 500).
func FuzzRunSkillArguments(f *testing.F) {
	f.Add("return-status", []byte(`{"rmaId":"rma-1"}`))
	f.Add("return-status", []byte(`{"orderId":"ord-1"}`))
	f.Add("return-status", []byte(`{"rmaId":"a","orderId":"b"}`))
	f.Add("return-status", []byte(`{"rmaId":"a b"}`))
	f.Add("return-status", []byte(`{"rmaId":null}`))
	f.Add("disposition-policy", []byte(`{"version":1}`))
	f.Add("disposition-policy", []byte(`{"version":0}`))
	f.Add("disposition-policy", []byte(`{"version":9223372036854775807}`))
	f.Add("disposition-policy", []byte(``))
	f.Add("disposition-policy", []byte(`{"versio":1}`))
	f.Add("nope", []byte(`{}`))
	deps := fuzzDeps()
	f.Fuzz(func(t *testing.T, skill string, args []byte) {
		if !json.Valid(args) && len(strings.TrimSpace(string(args))) != 0 {
			args = nil // arguments reach run() already parsed as a json.RawMessage
		}
		dto, p := run(context.Background(), deps, skillRequest{Skill: skill, Arguments: args})
		if p == nil {
			if n := fuzzResultCount(dto); n != 1 {
				t.Fatalf("skill %q answered with %d results and no problem, want exactly one", skill, n)
			}
			return
		}
		if p.Status != 400 && p.Status != 404 {
			t.Fatalf("skill %q args %q: status %d (%s), want 400 or 404 over empty repositories", skill, args, p.Status, p.Detail)
		}
		if p.Type == "" || p.Title == "" {
			t.Fatalf("problem without type/title: %+v", p)
		}
	})
}

// fuzzResultCount is how many of the skill DTO's result fields are set (an answer carries exactly one).
func fuzzResultCount(dto skillDTO) int {
	n := 0
	for _, set := range []bool{dto.Return != nil, dto.Returns != nil, dto.Policy != nil} {
		if set {
			n++
		}
	}
	return n
}

// fuzzCheckStatus checks one return-status answer against the documented shape rule for the id it was sent.
func fuzzCheckStatus(t *testing.T, key, id string, byRMA bool, dto skillDTO, p *problem) {
	t.Helper()
	switch {
	case !fuzzIDShapeOK(id):
		if p == nil || p.Status != 400 {
			t.Fatalf("%s %q is ill-shaped but got %+v", key, id, p)
		}
	case byRMA:
		if p == nil || p.Status != 404 {
			t.Fatalf("unknown rmaId %q: got %+v, want 404", id, p)
		}
	default:
		if p != nil || dto.Returns == nil || len(dto.Returns.Items) != 0 || dto.Returns.OrderID != id {
			t.Fatalf("orderId %q with no returns: got %+v %+v, want an empty list", id, dto, p)
		}
	}
}

// FuzzReturnStatusIDShape: the rmaId and orderId a caller sends are well-shaped exactly
// when they reach the repository (404 on an empty one); every other shape is a 400
// invalid-argument. Passing both, or neither, is always a 400.
func FuzzReturnStatusIDShape(f *testing.F) {
	for _, s := range []string{"rma-1", "", " ", "a b", "a/b", "a\tb", "a\x00b", strings.Repeat("x", 64), strings.Repeat("x", 65)} {
		f.Add(s, true)
		f.Add(s, false)
	}
	deps := fuzzDeps()
	f.Fuzz(func(t *testing.T, id string, byRMA bool) {
		if !utf8.ValidString(id) {
			t.Skip() // JSON text is UTF-8: json.Marshal would substitute U+FFFD, a different id
		}
		key := "orderId"
		if byRMA {
			key = "rmaId"
		}
		raw, err := json.Marshal(map[string]string{key: id})
		if err != nil {
			t.Skip()
		}
		both, _ := json.Marshal(map[string]string{"rmaId": id, "orderId": id})
		if _, p := deps.returnStatus(context.Background(), both); p == nil || p.Status != 400 {
			t.Fatalf("both rmaId and orderId (%q) must be a 400, got %+v", id, p)
		}
		dto, p := deps.returnStatus(context.Background(), raw)
		fuzzCheckStatus(t, key, id, byRMA, dto, p)
	})
}

// FuzzSkillRequestDecode: any bytes as the skill request document never panic, and an
// accepted one carries exactly the two documented keys (decodeStrict refuses the rest).
func FuzzSkillRequestDecode(f *testing.F) {
	for _, s := range []string{`{"skill":"return-status","arguments":{"rmaId":"r"}}`, `{"skill":"x"}`, `{"skil":"x"}`, `{"skill":"x"} {}`, `{"skill":"x"}}`, ``, `null`, `[]`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var req skillRequest
		if err := decodeStrict(raw, &req); err != nil {
			return
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			if req.Skill != "" || req.Arguments != nil {
				t.Fatalf("absent document decoded to %+v", req)
			}
			return
		}
		if len(req.Arguments) > 0 && !json.Valid(req.Arguments) {
			t.Fatalf("accepted arguments are not valid JSON: %q", req.Arguments)
		}
	})
}
