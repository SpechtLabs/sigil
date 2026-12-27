package test

import (
	"bytes"
	"context"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/sigil/cmd/internal/output"
	"github.com/spechtlabs/sigil/cmd/sigil/internal/project"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata")

// TestTest runs the testdata test files and compares what test prints,
// and the error it fails with, with the golden files.
func TestTest(t *testing.T) {
	const policies = "testdata/access/main.sigil"
	tests := []struct {
		name    string
		run     string
		format  output.Format
		paths   []string
		verbose bool
		noKind  bool // no --kind: the kind comes from the paths
	}{
		{name: "pass", paths: []string{"testdata/access"}},
		{name: "pass_verbose", paths: []string{"testdata/access"}, verbose: true},
		{name: "failures", paths: []string{policies, "testdata/failing"}},
		{name: "failures_json", paths: []string{policies, "testdata/failing"}, format: output.JSON},
		{name: "failures_yaml", paths: []string{policies, "testdata/failing"}, format: output.YAML},
		{name: "run_filter", paths: []string{policies, "testdata/failing"}, run: "^wrong", verbose: true},
		{name: "run_filter_none", paths: []string{"testdata/access"}, run: "matches nothing"},
		{name: "one_file", paths: []string{policies, "testdata/access/main_test.yaml"}},
		{name: "invalid", paths: []string{policies, "testdata/invalid"}},
		{name: "bad_yaml", paths: []string{policies, "testdata/badyaml"}},
		{name: "no_policy", paths: []string{policies, "testdata/nopolicy"}},
		{name: "broken_bundle", paths: []string{"testdata/broken"}},
		{name: "broken_bundle_json", paths: []string{"testdata/broken"}, format: output.JSON},
		{name: "no_test_files", paths: []string{policies}},
		{name: "invalid_run", paths: []string{"testdata/access"}, run: "("},
		{name: "kind_among_paths", paths: []string{"testdata/access.sigil", "testdata/access"}, noKind: true},
		{name: "missing_path", paths: []string{"testdata/nope"}},
		{name: "unrelated_error", paths: []string{"testdata/access", "testdata/unrelated"}, verbose: true},
		{name: "kind_error", paths: []string{"testdata/access", "testdata/brokenkind"}},
		{name: "roots", paths: []string{"testdata/roots"}, verbose: true, noKind: true},
		{name: "roots_json", paths: []string{"testdata/roots"}, format: output.JSON, noKind: true},
		{name: "roots_invalid", paths: []string{"testdata/roots/kinds.sigil", "testdata/roots/policies.sigil", "testdata/rootsbad"}, noKind: true},
		{name: "stubs", paths: []string{policies, "testdata/stubbed"}, verbose: true},
		{name: "stubs_enum", paths: []string{"testdata/enumstubs"}, verbose: true, noKind: true},
		{name: "stubs_enum_invalid", paths: []string{"testdata/enumstubs/tiers.sigil", "testdata/enumstubs/main.sigil", "testdata/enumbad"}, noKind: true},
		{name: "stubs_shape", paths: []string{policies, "testdata/badstubshape"}},
		{name: "stubs_invalid", paths: []string{policies, "testdata/badstubs"}},
		{name: "stubs_failing", paths: []string{policies, "testdata/stubfail"}},
		{name: "stubs_failing_json", paths: []string{policies, "testdata/stubfail"}, format: output.JSON},
		{name: "ordered", paths: []string{"testdata/ordered"}, verbose: true, noKind: true},
		{name: "ordered_json", paths: []string{"testdata/ordered"}, format: output.JSON, noKind: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			format := tt.format
			if format == "" {
				format = output.Text
			}
			kinds := []string{filepath.Join("testdata", "access.sigil")}
			if tt.noKind {
				kinds = nil
			}
			var out bytes.Buffer
			err := runTests(context.Background(), &out, &options{output: &format}, "", project.Sources{Paths: tt.paths, Kinds: kinds}, tt.run, tt.verbose)
			golden(t, tt.name, render(out.String(), err))
		})
	}
}

// TestCurrentDirectory checks that without paths, test searches the
// working directory, every level of it, kind file included.
func TestCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	inputs, err := filepath.Glob(filepath.Join("testdata", "access", "testdata", "*"))
	if err != nil {
		t.Fatal(err)
	}
	files := append([]string{"testdata/access.sigil", "testdata/access/main.sigil", "testdata/access/main_test.yaml"}, inputs...)
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(dir, filepath.FromSlash(f)[len("testdata")+1:])
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, src, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	format := output.Text
	var out bytes.Buffer
	if err := runTests(context.Background(), &out, &options{output: &format}, "", project.Sources{}, "", false); err != nil {
		t.Fatalf("runTests() = %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "ok    access/main_test.yaml") {
		t.Errorf("output = %q, want access/main_test.yaml run", out.String())
	}
}

// render joins what the command printed and the error it returned.
func render(out string, err humane.Error) string {
	if err == nil {
		return out + "--- ok ---\n"
	}
	s := out + "--- error ---\n" + err.Error() + "\n"
	for _, a := range err.Advice() {
		s += "advice: " + a + "\n"
	}
	return s
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Errorf("output differs from %s (run with -update to accept):\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

// TestConfigKinds checks that test loads the kind files the nearest
// sigil.yaml, or the one --config names, lists under kinds:.
func TestConfigKinds(t *testing.T) {
	tests := []struct {
		name    string
		config  string // sigil.yaml, one level above the policies
		flag    string // --config, relative to the policies
		wantErr string
	}{
		{name: "nearest", config: "kinds: [vendor/access.sigil]\n"},
		{name: "named", config: "kinds: vendor/access.sigil\n", flag: "../sigil.yaml"},
		{name: "missing kind file", config: "kinds: [vendor/nope.sigil]\n", wantErr: "the kind file ../vendor/nope.sigil can't be read"},
		{name: "invalid", config: "kinds: [vendor/access.sigil\n", wantErr: "invalid YAML"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"vendor/access.sigil": filepath.Join("testdata", "access.sigil")}
			err := filepath.WalkDir(filepath.Join("testdata", "access"), func(path string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					files[filepath.Join("policies", path[len(filepath.Join("testdata", "access"))+1:])] = path
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			for to, from := range files {
				src, err := os.ReadFile(from)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, to)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, to), src, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "sigil.yaml"), []byte(tt.config), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Join(dir, "policies"))
			format := output.Text
			var out bytes.Buffer
			herr := runTests(context.Background(), &out, &options{output: &format}, tt.flag, project.Sources{}, "", false)
			switch {
			case tt.wantErr == "" && herr != nil:
				t.Fatalf("runTests() = %v\n%s", herr, out.String())
			case tt.wantErr != "" && (herr == nil || !strings.Contains(herr.Error(), tt.wantErr)):
				t.Fatalf("runTests() = %v, want %q", herr, tt.wantErr)
			case tt.wantErr == "" && !strings.Contains(out.String(), "ok    main_test.yaml"):
				t.Errorf("output = %q, want main_test.yaml run", out.String())
			}
		})
	}
}

// TestUnreadableTestFile checks that a test file that can't be read is a
// result that says so, beside the others, rather than stopping the run.
func TestUnreadableTestFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file without read permission")
	}
	dir := t.TempDir()
	for name, from := range map[string]string{"main.sigil": "testdata/access/main.sigil", "secret_test.yaml": "testdata/access/main_test.yaml"} {
		src, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(dir, "secret_test.yaml")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	format := output.JSON
	var out bytes.Buffer
	err := runTests(context.Background(), &out, &options{output: &format}, "", project.Sources{Paths: []string{dir}, Kinds: []string{"testdata/access.sigil"}}, "", false)
	if err == nil || err.Error() != "1 of 1 test files couldn't run" {
		t.Errorf("runTests() = %v, want 1 of 1 test files couldn't run", err)
	}
	want := `"error": "` + filepath.ToSlash(secret) + ` couldn't be read: open ` + filepath.ToSlash(secret) + `: permission denied",`
	if !strings.Contains(out.String(), want) {
		t.Errorf("output = %s, want it to contain %s", out.String(), want)
	}
}
