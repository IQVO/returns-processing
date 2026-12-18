package mcp

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/claudioed/returns-processing/internal/adapters/outbound/memory"
	"github.com/claudioed/returns-processing/internal/application/usecases"
)

func fuzzDeps() Deps {
	rmas, policies := memory.NewRMAs(), memory.NewPolicies()
	return Deps{
		GetReturn:   &usecases.GetReturn{RMAs: rmas},
		ListByOrder: &usecases.ListReturnsByOrder{RMAs: rmas},
		GetPolicy:   &usecases.GetDispositionPolicy{Policies: policies},
	}
}

// fuzzIDShapeOK restates the handlers' id rule independently: after trimming white space,
// 1..64 bytes without space, tab, slash or NUL.
func fuzzIDShapeOK(raw string) bool {
	id := strings.TrimSpace(raw)
	return id != "" && len(id) <= maxIDLen && !strings.ContainsAny(id, " \t/\x00")
}

// FuzzToolIDArguments: any rma_id / order_id never panics; an ill-shaped one is the
// invalid-* tool error, a well-shaped one over an empty repository is rma-not-found (get)
// or an empty list (list), and no input ever yields internal-error.
func FuzzToolIDArguments(f *testing.F) {
	for _, s := range []string{"rma-1", "", "  ", " rma-1 ", "a b", "a/b", "a\x00b", strings.Repeat("x", 64), strings.Repeat("x", 65)} {
		f.Add(s)
	}
	d := fuzzDeps()
	f.Fuzz(func(t *testing.T, id string) {
		_, err := d.getReturn(context.Background(), getReturnInput{RMAID: id})
		wantGet := "rma-not-found"
		if !fuzzIDShapeOK(id) {
			wantGet = "invalid-rma-id"
		}
		if err == nil || !strings.HasPrefix(err.Error(), wantGet+":") {
			t.Fatalf("getReturn(%q) = %v, want a %s error", id, err, wantGet)
		}
		out, err := d.listReturnsByOrder(context.Background(), listReturnsByOrderInput{OrderID: id})
		if !fuzzIDShapeOK(id) {
			if err == nil || !strings.HasPrefix(err.Error(), "invalid-order-id:") {
				t.Fatalf("listReturnsByOrder(%q) = %v, want invalid-order-id", id, err)
			}
			return
		}
		if err != nil || out.Items == nil || len(out.Items) != 0 {
			t.Fatalf("listReturnsByOrder(%q) = %+v, %v, want an empty non-nil list", id, out, err)
		}
	})
}

// FuzzToolPolicyVersion: any version never panics; over an empty repository every version
// (current for <=0, a given one for >0) is the policy-not-found tool error.
func FuzzToolPolicyVersion(f *testing.F) {
	for _, v := range []int64{0, 1, -1, 1 << 62, -1 << 63} {
		f.Add(v)
	}
	d := fuzzDeps()
	f.Fuzz(func(t *testing.T, version int64) {
		_, err := d.getDispositionPolicy(context.Background(), getDispositionPolicyInput{Version: version})
		want := "policy-not-found: no disposition policy version exists yet"
		if version > 0 {
			want = "policy-not-found: no disposition policy version " + strconv.FormatInt(version, 10) + " exists"
		}
		if err == nil || err.Error() != want {
			t.Fatalf("getDispositionPolicy(%d) = %v, want %q (omitted or 0 reads the CURRENT policy)", version, err, want)
		}
	})
}
