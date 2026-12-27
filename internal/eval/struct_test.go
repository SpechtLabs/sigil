package eval_test

import (
	"reflect"
	"testing"

	"github.com/spechtlabs/sigil/internal/gokind"
)

type (
	// Step is a struct type a policy builds values of.
	Step struct {
		Upstream string   `policy:"upstream"`
		Until    *int64   `policy:"until"`
		Tags     []string `policy:"tags"`
	}
	RouteData struct {
		Via []Step `policy:"via"`
	}
	RouteInput struct {
		Model string `policy:"model"`
		First Step   `policy:"first"`
	}
)

func routeOptions() gokind.Options {
	return gokind.Options{
		Name: "Route", Version: 1, Input: typeOf[RouteInput](),
		Decisions: []gokind.Decision{
			{Name: "route", Payload: typeOf[RouteData](), Reasons: []string{"a", "b"}},
			{Name: "deny", Payload: typeOf[None](), Reasons: []string{"none"}},
		},
		Ranked:  true,
		Default: &gokind.Default{Decision: "deny", Reason: "none"},
	}
}

// TestStructValues builds struct values in a policy and reads them back
// as the Go type the kind was declared from.
func TestStructValues(t *testing.T) {
	eighty := int64(80)
	tests := []struct {
		name string
		src  string
		want []Step
	}{
		{
			name: "every field given",
			src:  "policy p: Route@1\nwhen true { route(reason: a, via: [Step(upstream: \"bedrock\", until: 80, tags: [\"x\"])]) }",
			want: []Step{{Upstream: "bedrock", Until: &eighty, Tags: []string{"x"}}},
		},
		{
			name: "an optional field left out is absent",
			src:  "policy p: Route@1\nwhen true { route(reason: a, via: [Step(upstream: \"bedrock\", tags: [])]) }",
			want: []Step{{Upstream: "bedrock", Tags: []string{}}},
		},
		{
			name: "a let holds a value, and its fields read back",
			src: "policy p: Route@1\nlet s = Step(upstream: model, until: 80, tags: [])\n" +
				"when s.upstream == \"m\" and s.until ?? 0 > 50 { route(reason: a, via: [s, Step(upstream: s.upstream, tags: [s.upstream])]) }",
			want: []Step{{Upstream: "m", Until: &eighty, Tags: []string{}}, {Upstream: "m", Tags: []string{"m"}}},
		},
		{
			name: "a built value sits next to one from input",
			src:  "policy p: Route@1\nwhen true { route(reason: a, via: [first, Step(upstream: \"second\", tags: first.tags)]) }",
			want: []Step{{Upstream: "in", Tags: []string{"t"}}, {Upstream: "second", Tags: []string{"t"}}},
		},
		{
			name: "values are built per evaluation inside a quantifier",
			src:  "policy p: Route@1\nwhen any u in [\"a\", \"b\"]: Step(upstream: u, tags: []).upstream == \"b\" { route(reason: b, via: []) }",
			want: []Step{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := compileWith(t, tt.src, routeOptions(), nil)
			out, err := p.Eval(&RouteInput{Model: "m", First: Step{Upstream: "in", Tags: []string{"t"}}})
			if err != nil {
				t.Fatalf("Eval() error: %v", err)
			}
			if len(out.Top) != 1 || out.Top[0].Decision.Name != "route" {
				t.Fatalf("top = %+v, want one route", out.Top)
			}
			got, ok := reflect.TypeAssert[RouteData](out.Top[0].Typed)
			if !ok {
				t.Fatalf("payload is a %T", out.Top[0].Typed.Interface())
			}
			if !reflect.DeepEqual(got.Via, tt.want) {
				t.Errorf("via = %+v, want %+v", got.Via, tt.want)
			}
		})
	}
}

// TestCollect builds one list from another.
func TestCollect(t *testing.T) {
	p := compileWith(t, "policy p: Route@1\nlet names = [\"bedrock\", \"foundry\"]\n"+
		"let steps = collect n in names: Step(upstream: n, tags: collect m in (filter x in names: x != n): m)\n"+
		"when \"foundry\" in (collect s in steps: s.upstream) and (all e in (collect s in first.tags: s == \"t\"): e) { route(reason: a, via: steps) }", routeOptions(), nil)
	out, err := p.Eval(&RouteInput{Model: "m", First: Step{Upstream: "in", Tags: []string{"t"}}})
	if err != nil {
		t.Fatalf("Eval() error: %v", err)
	}
	if len(out.Top) != 1 || out.Top[0].Decision.Name != "route" {
		t.Fatalf("top = %+v, want one route", out.Top)
	}
	data, _ := reflect.TypeAssert[RouteData](out.Top[0].Typed)
	got := data.Via
	want := []Step{{Upstream: "bedrock", Tags: []string{"foundry"}}, {Upstream: "foundry", Tags: []string{"bedrock"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("via = %+v, want %+v", got, want)
	}
}
