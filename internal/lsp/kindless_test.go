package lsp

import (
	"slices"
	"strings"
	"testing"
)

// The modules without a kind TestKindless adds to the test workspace.
const (
	namesModule  = "module gateway.names\n\nuse gateway.limits.{min_soak}\n\npub let platform_team = \"platform\"\npub let soak = min_soak\n"
	limitsModule = "// Limits every kind reads.\nmodule gateway.limits\n\npub let min_soak = 24h\n"
)

// kindlessView loads the test workspace with two modules without a kind
// added, and file's source replaced by src, whose marker is the cursor.
func kindlessView(t *testing.T, file, src string) (*view, int, *Snapshot) {
	t.Helper()
	files := testWorkspace(t)
	files[root+"/names.sigil"] = []byte(namesModule)
	files[root+"/limits.sigil"] = []byte(limitsModule)
	offset := strings.Index(src, marker)
	if offset < 0 {
		offset = len(src)
	}
	clean := []byte(strings.Replace(src, marker, "", 1))
	l := &memLoader{files: files}
	snap := l.Load(root, map[string][]byte{root + "/" + file: clean})
	return newView(snap.Project, root+"/"+file, clean), offset, snap
}

// TestKindlessComplete completes in and around modules without a kind:
// their statements and imports, and the imports of a policy that can use
// them.
func TestKindlessComplete(t *testing.T) {
	tests := []struct {
		name  string
		file  string
		src   string
		want  []string
		not   []string
		exact bool
	}{
		{name: "statement in a module without a kind", file: "names.sigil", src: "module gateway.names\n\n<|>", want: []string{"let", "pub let", "use"}, exact: true},
		{name: "statement after an import", file: "names.sigil", src: "module gateway.names\n\nuse gateway.limits\n\n<|>", want: []string{"let", "pub let", "use"}, exact: true},
		{name: "statement after a let", file: "names.sigil", src: "module gateway.names\n\nlet a = 1\n<|>", want: []string{"let", "pub let"}, exact: true},
		{name: "the module's name", file: "names.sigil", src: "module gateway.na<|>", exact: true},
		{name: "kind in the header", file: "names.sigil", src: "module gateway.names: <|>", want: []string{"DeployApproval"}, exact: true},
		{name: "use path in a module without a kind", file: "names.sigil", src: "module gateway.names\n\nuse <|>", want: []string{"gateway.limits"}, exact: true},
		{name: "use items", file: "names.sigil", src: "module gateway.names\n\nuse gateway.limits.{<|>", want: []string{"min_soak"}, exact: true},
		{name: "names in a let", file: "names.sigil", src: "module gateway.names\n\nuse gateway.limits.{min_soak}\n\nlet a = 1\npub let b = <|>", want: []string{"a", "min_soak"}, not: []string{"service", "release", "critical", "split"}},
		{name: "use path in a policy", file: "production.sigil", src: "policy payments.production: DeployApproval@2\n\nuse <|>", want: []string{"deploy.common", "deploy.guardrails", "gateway.limits", "gateway.names"}, exact: true},
		{name: "lets of a module without a kind in a policy", file: "production.sigil", src: "policy payments.production: DeployApproval@2\n\nuse gateway.names\n\nwhen names.<|>", want: []string{"platform_team", "soak"}, exact: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, offset, _ := kindlessView(t, tt.file, tt.src)
			items, _, _ := v.complete(offset)
			var got []string
			for _, it := range items {
				got = append(got, it.label)
			}
			for _, label := range tt.not {
				if slices.Contains(got, label) {
					t.Errorf("offered %q: %v", label, got)
				}
			}
			if tt.exact {
				if !slices.Equal(got, tt.want) {
					t.Errorf("completions = %v, want %v", got, tt.want)
				}
				return
			}
			for _, label := range tt.want {
				if !slices.Contains(got, label) {
					t.Errorf("didn't offer %q: %v", label, got)
				}
			}
		})
	}
}

// TestKindlessTarget hovers over names in a module without a kind and
// over a policy's imports of one, and follows them to their definitions.
func TestKindlessTarget(t *testing.T) {
	const policy = "policy payments.production: DeployApproval@2\n\nuse gateway.names.{platform_team}\n\nwhen actor.name == platform_team {\n  deny(reason: not_eligible)\n}\n"
	tests := []struct {
		name  string
		file  string
		src   string
		hover []string
		def   string
	}{
		{name: "an import in a module without a kind", file: "names.sigil", src: strings.Replace(namesModule, "{min_soak}", "{min_soak<|>}", 1), hover: []string{"pub let min_soak: duration", "From `gateway.limits`."}, def: "limits.sigil:4:9"},
		{name: "the imported module", file: "names.sigil", src: strings.Replace(namesModule, "use gateway.limits", "use gateway.limits<|>", 1), hover: []string{"module gateway.limits\n", "pub let min_soak: duration"}, def: "limits.sigil:2:8"},
		{name: "a let that reads an import", file: "names.sigil", src: strings.Replace(namesModule, "= min_soak", "= min_soak<|>", 1), hover: []string{"pub let min_soak: duration"}, def: "limits.sigil:4:9"},
		{name: "a policy's import of a module without a kind", file: "production.sigil", src: strings.Replace(policy, "use gateway.names", "use gateway.names<|>", 1), hover: []string{"module gateway.names\n", "pub let platform_team: string"}, def: "names.sigil:1:8"},
		{name: "a name a policy imports from one", file: "production.sigil", src: strings.Replace(policy, "== platform_team", "== platform_team<|>", 1), hover: []string{"pub let platform_team: string", "From `gateway.names`."}, def: "names.sigil:5:9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, offset, _ := kindlessView(t, tt.file, tt.src)
			got := v.targetAt(offset)
			if got == nil {
				t.Fatal("no target")
			}
			for _, want := range tt.hover {
				if !strings.Contains(got.hover, want) {
					t.Errorf("hover = %q, want it to hold %q", got.hover, want)
				}
			}
			if at := where(v, got.defs); at != tt.def {
				t.Errorf("definition = %s, want %s", at, tt.def)
			}
		})
	}
	t.Run("the header has nothing to show", func(t *testing.T) {
		v, offset, _ := kindlessView(t, "names.sigil", "module gateway<|>.names\n")
		if got := v.targetAt(offset); got != nil {
			t.Errorf("target = %+v, want none", got)
		}
	})
}

// TestKindlessDiagnostics loads a workspace whose module without a kind
// reads an input: the error is reported once, though every kind's group
// checks the module.
func TestKindlessDiagnostics(t *testing.T) {
	_, _, snap := kindlessView(t, "names.sigil", "module gateway.names\n\npub let team = actor.name\n")
	got := make([]string, 0, len(snap.Diagnostics))
	for _, e := range snap.Diagnostics {
		got = append(got, e.Msg)
	}
	if !slices.Equal(got, []string{"unknown name `actor`"}) {
		t.Errorf("diagnostics = %q, want the one unknown name", got)
	}
}
