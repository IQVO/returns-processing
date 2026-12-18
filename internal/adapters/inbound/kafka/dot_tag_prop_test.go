package kafka

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// TestWithDotTagProp: a rating <= 0 returns the tags untouched; a positive rating adds exactly one `dot:<n>` tag at
// the end unless the producer already sent a `dot:` tag, in which case nothing changes; the input is never mutated and
// folding twice is the same as folding once.
func TestWithDotTagProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		tags := rapid.SliceOfN(rapid.SampledFrom([]string{"hazmat", "fragile", "dot:3", "dot:", "Dot:2", "x dot:1"}), 0, 4).Draw(rt, "tags")
		dot := rapid.IntRange(-2, 9).Draw(rt, "dot")
		orig := slices.Clone(tags)
		got := WithDotTag(tags, dot)
		if !slices.Equal(tags, orig) {
			rt.Fatalf("WithDotTag mutated its input: %v -> %v", orig, tags)
		}
		hasDot := slices.ContainsFunc(orig, func(s string) bool { return strings.HasPrefix(s, "dot:") })
		want := orig
		if dot > 0 && !hasDot {
			want = append(slices.Clone(orig), "dot:"+strconv.Itoa(dot))
		}
		if !slices.Equal(got, want) {
			rt.Fatalf("WithDotTag(%v, %d) = %v, want %v", orig, dot, got, want)
		}
		if again := WithDotTag(got, dot); !slices.Equal(again, got) {
			rt.Fatalf("not idempotent: %v then %v", got, again)
		}
	})
}
