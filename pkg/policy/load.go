package policy

import (
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"testing/fstest"

	"github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/sigil/internal/bundle"
)

// Load reads every `.sigil` file in fsys into one bundle, indexes the
// documents by the names in their headers, and compiles the policy
// called name as the root. A file may hold several documents separated
// by `---`.
//
// Files are containers: one document per file, one per team or everything
// in one file all resolve the same way, and [embed.FS], [os.DirFS], [MapFS]
// and a mounted Kubernetes ConfigMap all work. Load reads every directory
// of fsys, in lexical order. It skips entries whose names start with `.`, and decides what's a
// file with [io/fs.Stat], which follows symbolic links, so a ConfigMap's
// symlinked keys load once each and kubelet's `..data` directory is
// skipped.
//
// The bundle may hold documents of several kinds. The kind takes the
// policies and modules whose headers name it, and the modules without a
// kind; a document written against another kind is left to that kind,
// though its name is taken, since a name has one definition in the whole
// bundle. A host with several kinds reads the files once with
// [ReadBundle] and passes the [*Bundle] to each kind's Load.
//
// Load checks the root and every document the root uses, through `use`
// and invocation, directly or through others. An error in a document the
// root doesn't use doesn't fail the load, as it doesn't fail
// `sigil check --policy`; `sigil check` without `--policy` checks every
// document. Two things fail the load wherever they are: a name the root
// uses that's defined twice, and text no document holds, such as a header
// that doesn't parse, since the document it was meant to be could be
// any. A kind document with the kind's name must match [Kind.Schema];
// kind documents for other kinds are ignored. The root must be a policy
// of this kind, not a module.
//
// The error is a [*CompileError] with every problem, its position and a
// fix hint, or an error from reading fsys.
func (k *Kind[In]) Load(fsys fs.FS, name string, opts ...LoadOption) (*Policy[In], error) {
	o := &loadOptions{params: Params{}}
	for _, opt := range opts {
		opt.apply(o)
	}
	b, err := k.read(fsys, o)
	if err != nil {
		return nil, err
	}
	return k.compile(b, name, o)
}

// LoadRoots reads fsys as [Kind.Load] does and compiles every root of
// the kind into one policy: every policy written against the kind that no
// other policy invokes, under a `when` or not. The policy evaluates as
// the union of the roots, exactly as a root policy that invokes each of
// them at its top level with no arguments would, so a new file takes part
// by being in the bundle, with no root document to list it in. Candidates
// and positions are those of each root compiled alone; no invocation is
// added to a call chain. Candidates of equal rank are ordered by their
// root's name, then by position.
//
// A root is compiled with no arguments, so a param without a default is a
// compile error naming the root, unless [Params] binds it. Params binds a
// name in every root that declares it; a name no root declares is a
// compile error. A policy meant to be invoked with arguments isn't a root
// once some policy invokes it.
//
// [Require] holds when some root reaches the required policy through
// top-level invocations only, which a required policy that no policy
// invokes does by being a root itself. Policies of a trusted source
// ([Trusted], [From]) are never roots: a root has to invoke them.
//
// LoadRoots checks every policy of the kind and every document they use.
// An error in a module no policy uses, or in a document of another kind,
// doesn't fail the load; what fails it wherever it is, is what fails
// [Kind.Load]. A bundle without a policy of the kind is a compile error.
//
// The policy's [Policy.Name] is "roots:" followed by the kind's name,
// and [Policy.Roots] lists the roots.
func (k *Kind[In]) LoadRoots(fsys fs.FS, opts ...LoadOption) (*Policy[In], error) {
	o := &loadOptions{params: Params{}}
	for _, opt := range opts {
		opt.apply(o)
	}
	b, err := k.read(fsys, o)
	if err != nil {
		return nil, err
	}
	return k.compileRoots(b, o)
}

// read builds the kind's bundle from fsys and the trusted sources the
// options name. A [*Bundle] isn't read or parsed again.
func (k *Kind[In]) read(fsys fs.FS, o *loadOptions) (*bundle.Bundle, error) {
	b := bundle.New(k.kind)
	if err := k.trust(b, o); err != nil {
		return nil, err
	}
	parsed, err := parsedOf(fsys)
	if err != nil {
		return nil, err
	}
	b.AddParsed(parsed)
	return b, nil
}

// parsedOf returns the parsed files of fsys: those a [*Bundle] holds, or
// else what reading and parsing fsys gives.
func parsedOf(fsys fs.FS) (*bundle.Parsed, humane.Error) {
	if b, ok := fsys.(*Bundle); ok && b != nil {
		return b.parsed, nil
	}
	return bundle.Read(fsys)
}

// Compile compiles the policy called name from src, a one-file bundle
// that may hold several documents separated by `---`. It is [Kind.Load]
// for a single source string, and suits tests and policies stored in a
// database. The root and every document it uses are checked against the
// kind, and a kind document with the kind's name must match
// [Kind.Schema].
//
// The error is a [*CompileError] listing every problem with a position and
// a fix hint. The source has no file name, so positions in it carry only
// the line, the column and the document's name.
func (k *Kind[In]) Compile(src, name string, opts ...LoadOption) (*Policy[In], error) {
	o := &loadOptions{params: Params{}}
	for _, opt := range opts {
		opt.apply(o)
	}
	b := bundle.New(k.kind)
	if err := k.trust(b, o); err != nil {
		return nil, err
	}
	b.Add("", []byte(src))
	return k.compile(b, name, o)
}

// trust loads the sources Trusted and From named into a trusted bundle,
// Trusted's first. Several options may share a source; each source is
// read once. A nil source, or one that holds no policy or module, is an
// error: it would protect nothing, and the likely cause is an ignored
// error or a wrong directory.
func (k *Kind[In]) trust(b *bundle.Bundle, o *loadOptions) error {
	type source struct {
		fsys  fs.FS
		named string // how the options name it, for the error
	}
	var sources []source
	for i, fsys := range o.trusted {
		named := "passed to Trusted"
		if len(o.trusted) > 1 {
			named = fmt.Sprintf("of Trusted option %d of %d", i+1, len(o.trusted))
		}
		sources = append(sources, source{fsys, named})
	}
	for _, r := range o.requires {
		if r.trusting {
			sources = append(sources, source{r.from, "From names for " + r.name})
		}
	}
	var trusted *bundle.Bundle
	var seen []fs.FS
	for _, src := range sources {
		if src.fsys == nil {
			return humane.New("the trusted source "+src.named+" is nil",
				"pass the fs.FS that holds the trusted documents; when building it returned an error, handle that error rather than passing nil")
		}
		if slices.ContainsFunc(seen, func(prev fs.FS) bool { return sameSource(prev, src.fsys) }) {
			continue
		}
		seen = append(seen, src.fsys)
		if trusted == nil {
			trusted = bundle.New(k.kind)
		}
		before, failed := trusted.Read(), len(trusted.Errors())
		parsed, err := parsedOf(src.fsys)
		if err != nil {
			return humane.Wrap(err, "the trusted source "+src.named+" couldn't be read", "check the directory passed to fs.Sub, or the //go:embed pattern")
		}
		trusted.AddParsed(parsed)
		// A source whose files don't parse holds nothing either, but its
		// parse errors are the cause, and the compile reports them.
		if trusted.Read() == before && len(trusted.Errors()) == failed {
			return humane.New("the trusted source "+src.named+" holds no policies or modules",
				"a trusted source is read like the bundle: every .sigil file in every directory, skipping names that start with `.`; check the directory passed to fs.Sub, or the //go:embed pattern")
		}
	}
	if trusted != nil {
		b.Trust(trusted)
	}
	return nil
}

// Filesystems can be map-backed values, such as fstest.MapFS. They can't
// be interface map keys. Compare those by map identity, and comparable
// implementations by value. Other value implementations have no identity;
// callers can pass a pointer to share one across several requirements.
func sameSource(a, b fs.FS) bool {
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	if x.Type() != y.Type() {
		return false
	}
	if x.Comparable() && y.Comparable() {
		return a == b
	}
	return x.Kind() == reflect.Map && x.Pointer() == y.Pointer()
}

// MapFS turns a map of file names to contents, such as the data of a
// Kubernetes ConfigMap read through the API, into an [io/fs.FS] that
// [Kind.Load], [Kind.LoadRoots] and [ReadBundle] read. Keys need the `.sigil` extension to be loaded, like
// any other file. MapFS copies the contents, so later changes to files
// don't affect the result.
func MapFS(files map[string]string) fs.FS {
	m := fstest.MapFS{}
	for name, src := range files {
		m[name] = &fstest.MapFile{Data: []byte(src)}
	}
	return m
}
