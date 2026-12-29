package policy

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing/fstest"

	"github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/sigil/internal/bundle"
	"github.com/spechtlabs/sigil/internal/diag"
)

// Bundle is the `.sigil` files of one source, read and parsed once, for a
// host with several kinds: each kind compiles its own policies from the
// same Bundle, so every file is read and parsed once per reload however
// many kinds there are, and every kind sees the same bytes.
//
//	b, err := policy.ReadBundle(policy.MapFS(cm.Data))
//	// ...
//	deploy, err := Deploy.LoadRoots(b)
//	access, err := Access.LoadRoots(b)
//
// A Bundle is itself an [io/fs.FS], a snapshot of the files it read, so it
// goes wherever a source goes: [Kind.Load], [Kind.LoadRoots], [Trusted] and
// [From]. Those recognize a *Bundle and reuse its parsed documents.
//
// Each kind compiles alone. A document that doesn't parse or check fails
// the kinds whose roots use it, and each of them returns its own
// [*CompileError]; the other kinds compile, so a host keeps the last good
// policy of the kinds that failed and swaps in the rest. What fails every
// kind is text no document holds, such as a header that doesn't parse.
//
// A Bundle is immutable and safe for concurrent use.
type Bundle struct {
	parsed *bundle.Parsed
	files  fstest.MapFS
}

// ReadBundle reads every `.sigil` file in fsys and parses it, as
// [Kind.Load] reads them: every directory, in lexical order, skipping
// entries whose names start with `.` and following symbolic links. It
// keeps a copy of nothing but those files.
//
// The error is one from reading fsys. A file that doesn't parse isn't an
// error here: the kinds that load from the Bundle report it, each for the
// documents its roots use.
func ReadBundle(fsys fs.FS) (*Bundle, error) {
	if b, ok := fsys.(*Bundle); ok && b != nil {
		return b, nil
	}
	if fsys == nil {
		return nil, humane.New("the source passed to ReadBundle is nil",
			"pass the fs.FS that holds the policies; when building it returned an error, handle that error rather than passing nil")
	}
	parsed, err := bundle.Read(fsys)
	if err != nil {
		return nil, err
	}
	b := &Bundle{parsed: parsed, files: fstest.MapFS{}}
	for _, name := range parsed.Files() {
		b.files[name] = &fstest.MapFile{Data: parsed.Source(name)}
	}
	return b, nil
}

// Open implements [io/fs.FS] over the files the Bundle read.
func (b *Bundle) Open(name string) (fs.File, error) {
	return b.files.Open(name) //nolint:wrapcheck // an fs.FS returns the *fs.PathError as is
}

// Kinds returns the kinds the Bundle's policies and modules are written
// against, by the names in their headers, sorted. Modules without a kind
// name none. A host compares the list with the kinds it loads, or calls
// [Bundle.CheckKinds].
func (b *Bundle) Kinds() []string {
	var out []string
	for _, h := range b.parsed.Headers() {
		if h.Kind != "" && !slices.Contains(out, h.Kind) {
			out = append(out, h.Kind)
		}
	}
	slices.Sort(out)
	return out
}

// CheckKinds checks that every policy and module of the Bundle is written
// against one of the kinds named, the kinds the host loads, or against no
// kind. A kind compiles the documents that name it and passes over the
// rest, so a document whose header misspells its kind would otherwise take
// part in nothing, without an error. Call it once per reload, with
// [Kind.Name] of every kind:
//
//	if err := b.CheckKinds(Deploy.Name(), Access.Name()); err != nil {
//		// keep every kind's last good policy
//	}
//
// The error is a [*CompileError] with one diagnostic per document, at the
// kind its header names.
func (b *Bundle) CheckKinds(kinds ...string) error {
	known := slices.Clone(kinds)
	slices.Sort(known)
	var errs diag.ErrorList
	docs := map[*diag.Error]string{}
	for _, h := range b.parsed.Headers() {
		if h.Kind == "" || slices.Contains(known, h.Kind) {
			continue
		}
		what := "policy"
		if h.Module {
			what = "module"
		}
		help := "the host loads no kinds from this bundle"
		if len(known) > 0 {
			help = "the host loads: " + strings.Join(known, ", ")
		}
		if near, ok := diag.Nearest(h.Kind, known); ok {
			help = fmt.Sprintf("did you mean `%s`? %s", near, help)
		}
		e := &diag.Error{
			File: h.File, Doc: h.Name, Pos: h.Pos, End: h.End,
			Msg:  fmt.Sprintf("%s %s is written against kind %s, which the host doesn't load", what, h.Name, h.Kind),
			Help: help,
		}
		docs[e] = h.Name
		errs = append(errs, e)
	}
	if errs == nil {
		return nil
	}
	out := &CompileError{}
	parts := make([]string, len(errs))
	for i, e := range errs {
		parts[i] = strings.TrimRight(diag.RenderWith(e, b.parsed.Source(e.File), diag.Plain), "\n")
		out.Diagnostics = append(out.Diagnostics, Diagnostic{
			Message:  e.Msg,
			Help:     e.Help,
			Position: position(e.File, docs[e], e.Pos),
			End:      position(e.File, "", e.End),
		})
	}
	out.rendered = strings.Join(parts, "\n\n")
	return out
}
