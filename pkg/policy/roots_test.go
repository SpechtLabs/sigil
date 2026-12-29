package policy_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spechtlabs/sigil/pkg/policy"
)

// A tree of two kinds and a module without a kind, for the tests of one
// bundle read for several kinds.
var manyKinds = map[string]string{
	"names.sigil": "module gateway.names\n\npub let platform_team = \"platform\"\npub let min_soak = 24h\n",
	"deploy/guardrails.sigil": `policy deploy.guardrails: DeployApproval@1

use gateway.names.{min_soak}

when release.soak < min_soak {
  deny(reason: soak_too_short)
}
`,
	"deploy/payments.sigil": `policy payments.production: DeployApproval@1

when "release_manager" in actor.roles {
  approve(reason: release_manager)
}
`,
	"access/engineering.sigil": `policy access.engineering: AccessGrant@1

use gateway.names.{platform_team}

when platform_team in actor.teams {
  write(reason: platform_member)
}
`,
}

// plus returns manyKinds with more files, or with files replaced.
func plus(files map[string]string) map[string]string {
	out := maps.Clone(manyKinds)
	maps.Copy(out, files)
	return out
}

// TestLoadRoots loads the union of a kind's roots from trees of several
// kinds, and checks which policies are roots, what fails the load and
// what it leaves alone.
func TestLoadRoots(t *testing.T) {
	platform := policy.MapFS(platformFiles)
	tests := []struct {
		name   string
		files  map[string]string
		opts   []policy.LoadOption
		roots  []string // the roots of DeployApproval, when the load succeeds
		input  Input    // evaluated when the load succeeds
		reason string   // the reason the evaluation decides
		err    string   // a substring of the error, when the load fails
		help   string   // a substring of the error's help
	}{
		{
			name:  "every policy of the kind nothing invokes is a root",
			files: manyKinds,
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: time.Hour}, Actor: Actor{Roles: []string{"release_manager"}}}, reason: "soak_too_short",
		},
		{
			name: "a policy invoked under a when isn't a root",
			files: plus(map[string]string{"deploy/freeze.sigil": "policy deploy.freeze: DeployApproval@1\n\nparam days: int\n\nwhen days > 0 {\n  deny(reason: not_eligible)\n}\n",
				"deploy/payments.sigil": "policy payments.production: DeployApproval@1\n\nuse deploy.freeze\n\nwhen release.hotfix {\n  freeze(days: 1)\n}\n"}),
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: 48 * time.Hour, Hotfix: true}}, reason: "not_eligible",
		},
		{
			name:  "a policy another kind's policy shares a module with is still a root",
			files: plus(map[string]string{"access/more.sigil": "policy access.more: AccessGrant@1\n\nuse gateway.names\n"}),
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: 48 * time.Hour}}, reason: "no_rule_matched",
		},
		{
			name:  "a module nothing uses that doesn't check is left alone",
			files: plus(map[string]string{"deploy/unused.sigil": "module deploy.unused: DeployApproval@1\n\npub let late = release.sok > 1h\n"}),
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: 48 * time.Hour}}, reason: "no_rule_matched",
		},
		{
			name:  "a document of another kind that doesn't parse is left alone",
			files: plus(map[string]string{"access/broken.sigil": "policy access.broken: AccessGrant@1\n\nwhen {\n"}),
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: 48 * time.Hour}}, reason: "no_rule_matched",
		},
		{
			name:  "a policy of the kind that doesn't check fails the load",
			files: plus(map[string]string{"deploy/broken.sigil": "policy deploy.broken: DeployApproval@1\n\nwhen release.sok > 1h {\n  deny(reason: a)\n}\n"}),
			err:   `deploy/broken.sigil:3:14: error: unknown field "sok" on type Release`,
		},
		{
			name:  "a module without a kind that a root uses and that doesn't check fails the load",
			files: plus(map[string]string{"names.sigil": "module gateway.names\n\npub let platform_team = \"platform\"\npub let min_soak = release.soak\n"}),
			err:   "names.sigil:4:20 (gateway.names): error: unknown name `release`",
			help:  "a module without a kind holds constants: literals, its own lets and the lets of other modules without a kind",
		},
		{
			name:  "a header that doesn't parse fails the load, whatever kind it was meant for",
			files: plus(map[string]string{"access/broken.sigil": "policy : AccessGrant@1\n"}),
			err:   "access/broken.sigil:1:8: error: expected a name after `policy`",
		},
		{
			name:  "a name the roots use that's defined twice fails the load, across kinds",
			files: plus(map[string]string{"access/names.sigil": "module gateway.names: AccessGrant@1\n\npub let platform_team = \"core\"\n"}),
			err:   "module gateway.names is defined twice",
		},
		{
			name:  "a name defined twice that no root of the kind uses is left alone",
			files: plus(map[string]string{"access/twice.sigil": "policy access.engineering: AccessGrant@1\n"}),
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: 48 * time.Hour}}, reason: "no_rule_matched",
		},
		{
			name:  "a bundle without a policy of the kind",
			files: map[string]string{"names.sigil": manyKinds["names.sigil"], "access/engineering.sigil": manyKinds["access/engineering.sigil"]},
			err:   "error: bundle has no DeployApproval policy",
			help:  "the bundle's documents are written against: AccessGrant",
		},
		{
			name: "an empty bundle",
			err:  "error: bundle has no DeployApproval policy",
		},
		{
			name:  "Params names a param no root declares",
			files: manyKinds,
			opts:  []policy.LoadOption{policy.Params{"min_soak": time.Hour}},
			err:   `error: no root of DeployApproval has a param "min_soak"`,
			help:  "the roots are: deploy.guardrails, payments.production",
		},
		{
			name:  "a trusted policy is never a root",
			files: map[string]string{"deploy/payments.sigil": manyKinds["deploy/payments.sigil"]},
			opts:  []policy.LoadOption{policy.Trusted(platform)},
			roots: []string{"payments.production"},
			input: Input{Release: Release{Soak: time.Minute}}, reason: "no_rule_matched",
		},
		{
			name:  "a policy of the kind that takes a trusted name fails the load",
			files: map[string]string{"deploy/mine.sigil": "policy deploy.guardrails: DeployApproval@1\n"},
			opts:  []policy.LoadOption{policy.Trusted(platform)},
			err:   "deploy/mine.sigil:1:8: error: policy deploy.guardrails is defined twice",
			help:  "the name belongs to the trusted source",
		},
		{
			name:  "a required trusted policy that no root invokes",
			files: map[string]string{"deploy/payments.sigil": manyKinds["deploy/payments.sigil"]},
			opts:  []policy.LoadOption{policy.Require("deploy.guardrails", policy.From(platform))},
			err:   "error: no root of DeployApproval invokes deploy.guardrails",
			help:  "the roots are payments.production",
		},
		{
			name:  "a required trusted policy that a root invokes",
			files: map[string]string{"teams/payments.sigil": teamPolicy},
			opts:  []policy.LoadOption{policy.Require("deploy.guardrails", policy.From(platform))},
			roots: []string{"payments.production"},
			input: Input{Release: Release{Soak: time.Minute, Hotfix: true}}, reason: "soak_too_short",
		},
		{
			name:  "a required policy that's a root itself",
			files: manyKinds,
			opts:  []policy.LoadOption{policy.Require("deploy.guardrails")},
			roots: []string{"deploy.guardrails", "payments.production"},
			input: Input{Release: Release{Soak: 48 * time.Hour}}, reason: "no_rule_matched",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Deploy.LoadRoots(policy.MapFS(tt.files), tt.opts...)
			if tt.err != "" {
				var ce *policy.CompileError
				if !errors.As(err, &ce) || !strings.Contains(err.Error(), tt.err) || !strings.Contains(err.Error(), tt.help) {
					t.Fatalf("LoadRoots() error = %v, want %q with help %q", err, tt.err, tt.help)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadRoots: %v", err)
			}
			if got := p.Roots(); !slices.Equal(got, tt.roots) {
				t.Errorf("Roots() = %v, want %v", got, tt.roots)
			}
			if p.Name() != "roots:DeployApproval" {
				t.Errorf("Name() = %q", p.Name())
			}
			res, err := p.Eval(context.Background(), tt.input)
			if err != nil || res.Reason != tt.reason {
				t.Errorf("Eval = %+v, %v; want reason %s", res, err, tt.reason)
			}
		})
	}
}

// TestLoadAmongKinds loads one root from a tree that holds documents of
// other kinds, which a kind leaves to their own.
func TestLoadAmongKinds(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		root  string
		err   string // a substring of the error, when the load fails
		help  string // a substring of the error's help
	}{
		{name: "documents of another kind are left alone", files: manyKinds, root: "payments.production"},
		{name: "a policy imports a module without a kind", files: manyKinds, root: "deploy.guardrails"},
		{
			name:  "another root of the kind that doesn't check is left alone",
			files: plus(map[string]string{"deploy/broken.sigil": "policy deploy.broken: DeployApproval@1\n\nwhen release.sok > 1h {\n  deny(reason: a)\n}\n"}),
			root:  "payments.production",
		},
		{
			name:  "a kind document for another kind is ignored",
			files: plus(map[string]string{"access/kind.sigil": Access.Schema()}),
			root:  "payments.production",
		},
		{
			name: "the root is a policy of another kind", files: manyKinds, root: "access.engineering",
			err:  "access/engineering.sigil:1:28: error: policy access.engineering is written against kind AccessGrant, not DeployApproval",
			help: "load access.engineering with the AccessGrant kind",
		},
		{
			name:  "a policy imports a module of another kind",
			files: plus(map[string]string{"deploy/payments.sigil": "policy payments.production: DeployApproval@1\n\nuse access.engineering\n"}),
			root:  "payments.production",
			err:   "deploy/payments.sigil:3:5 (payments.production): error: `access.engineering` is written against another kind, AccessGrant",
			help:  "a document imports documents of its own kind and modules without a kind",
		},
		{
			name:  "a module without a kind imports a module of a kind",
			files: plus(map[string]string{"names.sigil": "module gateway.names\n\nuse deploy.vocabulary\n\npub let min_soak = 24h\n", "deploy/vocabulary.sigil": platformFiles["deploy/vocabulary.sigil"]}),
			root:  "deploy.guardrails",
			err:   "names.sigil:3:5 (gateway.names): error: `deploy.vocabulary` is written against kind DeployApproval, and gateway.names has no kind",
			help:  "a module without a kind can be imported by every kind, so it imports only modules without a kind",
		},
		{
			name:  "the root is a module without a kind",
			files: manyKinds, root: "gateway.names",
			err: "gateway.names is a module",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Deploy.Load(policy.MapFS(tt.files), tt.root)
			if tt.err != "" {
				var ce *policy.CompileError
				if !errors.As(err, &ce) || !strings.Contains(err.Error(), tt.err) || !strings.Contains(err.Error(), tt.help) {
					t.Fatalf("Load() error = %v, want %q with help %q", err, tt.err, tt.help)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := p.Roots(); !slices.Equal(got, []string{tt.root}) {
				t.Errorf("Roots() = %v, want the root", got)
			}
		})
	}
}

// TestReadBundle reads a tree once and loads two kinds from it: each file
// is read once, the Bundle is a file system of what it read, and a kind
// whose roots don't check fails alone.
func TestReadBundle(t *testing.T) {
	files := plus(map[string]string{
		"deploy/vocabulary.sigil": platformFiles["deploy/vocabulary.sigil"],
		"access/oncall.sigil":     "policy access.oncall: AccessGrant@1\n\nwhen \"oncall\" in actor.role {\n  admin(reason: oncall)\n}\n",
		"README.md":               "not a policy",
	})
	source := &countingFS{FS: policy.MapFS(files), reads: map[string]int{}}
	b, err := policy.ReadBundle(source)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Kinds(); !slices.Equal(got, []string{"AccessGrant", "DeployApproval"}) {
		t.Errorf("Kinds() = %v", got)
	}

	deploy, err := Deploy.LoadRoots(b)
	if err != nil {
		t.Fatalf("Deploy.LoadRoots: %v", err)
	}
	if got := deploy.Roots(); !slices.Equal(got, []string{"deploy.guardrails", "payments.production"}) {
		t.Errorf("Roots() = %v", got)
	}
	_, err = Access.LoadRoots(b)
	var ce *policy.CompileError
	if !errors.As(err, &ce) || len(ce.Diagnostics) != 1 || ce.Diagnostics[0].Position.File != "access/oncall.sigil" {
		t.Errorf("Access.LoadRoots() error = %v, want the one diagnostic in access/oncall.sigil", err)
	}
	if _, err := Access.Load(b, "access.engineering"); err != nil {
		t.Errorf("Access.Load of a root that checks: %v", err)
	}
	team := policy.MapFS(map[string]string{"teams/payments.sigil": "policy payments.staging: DeployApproval@1\n\nuse deploy.vocabulary.{is_hotfix}\n\nwhen is_hotfix {\n  approve(reason: release_manager)\n}\n"})
	if _, err := Deploy.LoadRoots(team, policy.Trusted(b), policy.Require("deploy.guardrails", policy.From(b))); err == nil || !strings.Contains(err.Error(), "no root of DeployApproval invokes deploy.guardrails") {
		t.Errorf("LoadRoots with the Bundle as a trusted source: error = %v, want the required policy missed", err)
	}
	for name, n := range source.reads {
		if n != 1 {
			t.Errorf("%s was read %d times, want once", name, n)
		}
	}
	if len(source.reads) != 6 {
		t.Errorf("read %d files, want the 6 .sigil files: %v", len(source.reads), source.reads)
	}

	if again, err := policy.ReadBundle(b); err != nil || again != b {
		t.Errorf("ReadBundle(b) = %p, %v; want b itself", again, err)
	}
	if err := fstest.TestFS(b, "names.sigil", "deploy/guardrails.sigil", "access/oncall.sigil"); err != nil {
		t.Errorf("the Bundle as a file system: %v", err)
	}
	if _, err := fs.Stat(b, "README.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the Bundle holds README.md: %v", err)
	}
	if _, err := policy.ReadBundle(nil); err == nil || !strings.Contains(err.Error(), "the source passed to ReadBundle is nil") {
		t.Errorf("ReadBundle(nil) error = %v", err)
	}
}

// TestCheckKinds checks the documents of a bundle against the kinds a
// host loads.
func TestCheckKinds(t *testing.T) {
	typo := plus(map[string]string{"deploy/typo.sigil": "module deploy.typo: DeployAproval@1\n"})
	tests := []struct {
		name  string
		files map[string]string
		kinds []string
		want  []policy.Diagnostic
	}{
		{name: "every kind is loaded", files: manyKinds, kinds: []string{"DeployApproval", "AccessGrant"}},
		{name: "a bundle of modules without a kind", files: map[string]string{"names.sigil": manyKinds["names.sigil"]}},
		{name: "a misspelled kind", files: typo, kinds: []string{"AccessGrant", "DeployApproval"}, want: []policy.Diagnostic{{
			Message:  "module deploy.typo is written against kind DeployAproval, which the host doesn't load",
			Help:     "did you mean `DeployApproval`? the host loads: AccessGrant, DeployApproval",
			Position: policy.Position{File: "deploy/typo.sigil", Document: "deploy.typo", Line: 1, Column: 21},
			End:      policy.Position{File: "deploy/typo.sigil", Line: 1, Column: 34},
		}}},
		{name: "no kinds", files: map[string]string{"access/engineering.sigil": manyKinds["access/engineering.sigil"]}, want: []policy.Diagnostic{{
			Message:  "policy access.engineering is written against kind AccessGrant, which the host doesn't load",
			Help:     "the host loads no kinds from this bundle",
			Position: policy.Position{File: "access/engineering.sigil", Document: "access.engineering", Line: 1, Column: 28},
			End:      policy.Position{File: "access/engineering.sigil", Line: 1, Column: 39},
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := policy.ReadBundle(policy.MapFS(tt.files))
			if err != nil {
				t.Fatal(err)
			}
			err = b.CheckKinds(tt.kinds...)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("CheckKinds() = %v, want nil", err)
				}
				return
			}
			var ce *policy.CompileError
			if !errors.As(err, &ce) || !slices.Equal(ce.Diagnostics, tt.want) {
				t.Fatalf("CheckKinds() = %#v, want %#v", err, tt.want)
			}
			if !strings.Contains(err.Error(), tt.want[0].Message) || !strings.Contains(err.Error(), "= help: "+tt.want[0].Help) {
				t.Errorf("Error() = %s", err)
			}
		})
	}
}

// TestBundleConcurrent loads both kinds from one Bundle on many
// goroutines; run with -race.
func TestBundleConcurrent(t *testing.T) {
	b, err := policy.ReadBundle(policy.MapFS(manyKinds))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := Deploy.LoadRoots(b); err != nil {
				t.Errorf("Deploy.LoadRoots: %v", err)
			}
			if _, err := Access.Load(b, "access.engineering"); err != nil {
				t.Errorf("Access.Load: %v", err)
			}
			if err := b.CheckKinds(Deploy.Name(), Access.Name()); err != nil {
				t.Errorf("CheckKinds: %v", err)
			}
		})
	}
	wg.Wait()
}
