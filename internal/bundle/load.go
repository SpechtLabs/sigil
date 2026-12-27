package bundle

import (
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/sigil/internal/ast"
	"github.com/spechtlabs/sigil/internal/diag"
	"github.com/spechtlabs/sigil/internal/parser"
	"github.com/spechtlabs/sigil/internal/token"
)

// Parsed is the files of one source, read and parsed once. Any number of
// bundles add it with [Bundle.AddParsed], one per kind, so a host with
// several kinds parses each file once however many kinds it loads. A
// Parsed is immutable, and safe to add to bundles from several goroutines
// at once.
type Parsed struct {
	files []*parsedFile
}

// parsedFile is one file of a Parsed: its source, the documents that
// parsed, and the parse errors.
type parsedFile struct {
	name string
	src  []byte
	docs []ast.Doc
	errs diag.ErrorList
}

// Header is the header of one policy or module of a [Parsed].
type Header struct {
	Name   string    // the document's name
	Kind   string    // the kind its header names; empty for a module without a kind
	File   string    // the file it's in
	Pos    token.Pos // of the kind's name, or of the document's when it has no kind
	End    token.Pos
	Module bool
}

// Read reads and parses every `.sigil` file in fsys, in every directory,
// skipping entries whose names start with `.`. What's a file is decided
// with fs.Stat, which follows symbolic links, so the keys of a mounted
// ConfigMap, each a link into `..data`, are read once.
//
// The files are in sorted path order, named by their path in fsys. The
// error reports only an entry that can't be read; parse errors stay in
// the Parsed, for the bundles that add it.
func Read(fsys fs.FS) (*Parsed, humane.Error) {
	files, err := walkFS(fsys, ".")
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	p := &Parsed{files: make([]*parsedFile, 0, len(files))}
	for _, f := range files {
		src, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, humane.Wrap(err, "policy file "+f+" couldn't be read", "check the file's permissions")
		}
		p.add(f, src)
	}
	return p, nil
}

// Parse parses src as the one file of a [Parsed], named file.
func Parse(file string, src []byte) *Parsed {
	p := &Parsed{}
	p.add(file, src)
	return p
}

// add parses src as file and keeps it.
func (p *Parsed) add(file string, src []byte) {
	f, errs := parser.ParseFile(file, src)
	p.files = append(p.files, &parsedFile{name: file, src: src, docs: f.Docs, errs: errs})
}

// Files returns the name of every file read, in sorted path order.
func (p *Parsed) Files() []string {
	out := make([]string, len(p.files))
	for i, f := range p.files {
		out[i] = f.name
	}
	return out
}

// Source returns the source of the file called name, or nil for a file
// that wasn't read. The caller must not modify it.
func (p *Parsed) Source(name string) []byte {
	for _, f := range p.files {
		if f.name == name {
			return f.src
		}
	}
	return nil
}

// Headers returns the header of every policy and module that parsed, in
// read order.
func (p *Parsed) Headers() []Header {
	var out []Header
	for _, f := range p.files {
		for _, doc := range f.docs {
			var name *ast.PolicyName
			var ref *ast.Ident
			module := false
			switch d := doc.(type) {
			case *ast.PolicyDoc:
				name, ref = d.Name, d.Kind
			case *ast.ModuleDoc:
				name, ref, module = d.Name, d.Kind, true
			}
			if name == nil {
				continue
			}
			h := Header{Name: name.String(), File: f.name, Pos: name.Pos(), End: name.End(), Module: module}
			if ref != nil {
				h.Kind, h.Pos, h.End = ref.Name, ref.Pos(), ref.End()
			}
			out = append(out, h)
		}
	}
	return out
}

// Load reads every `.sigil` file in fsys into the bundle, as [Read]
// reads them and [Bundle.AddParsed] adds them.
//
// A bundle may load several sources, as a trusted bundle does, and two
// of them may hold a file of the same path: each document keeps its own
// source. A document that's a copy of one an earlier source defines,
// byte for byte, is left out rather than defined twice. The error
// reports only an entry that can't be read; parse errors stay in the
// bundle, as [Bundle.Add] leaves them.
func (b *Bundle) Load(fsys fs.FS) humane.Error {
	p, err := Read(fsys)
	if err != nil {
		return err
	}
	b.AddParsed(p)
	return nil
}

// AddParsed adds the files of p as one source, as [Bundle.Load] adds the
// files it reads: each file's parse errors are recorded and its documents
// indexed by name. The bundle shares p's trees and sources, and never
// modifies them.
func (b *Bundle) AddParsed(p *Parsed) {
	if p == nil {
		return
	}
	b.loaded++
	for _, f := range p.files {
		for _, e := range f.errs {
			own := *e
			b.report(f.src, &own)
		}
		b.add(f.name, f.src, f.docs, true)
	}
}

// Loads reports whether [Bundle.Load] reads a file at p, a slash-separated
// path in an fs.FS: it ends in `.sigil` and none of its elements is one
// Load skips. A tool that writes files for Load to read checks its paths
// with it, since a skipped file isn't an error, only absent.
func Loads(p string) bool {
	if !strings.HasSuffix(p, ".sigil") {
		return false
	}
	for elem := range strings.SplitSeq(p, "/") {
		if skipped(elem) {
			return false
		}
	}
	return true
}

// walkFS collects the `.sigil` files under dir.
func walkFS(fsys fs.FS, dir string) ([]string, humane.Error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, humane.Wrap(err, "directory "+dir+" of the policy bundle couldn't be read", "check that the fs.FS is readable; every `.sigil` file in it is loaded")
	}
	var files []string
	for _, e := range entries {
		if skipped(e.Name()) {
			continue
		}
		p := path.Join(dir, e.Name())
		info, err := fs.Stat(fsys, p)
		if err != nil {
			return nil, humane.Wrap(err, p+" in the policy bundle can't be read", "a symbolic link there may be dangling")
		}
		switch {
		case info.IsDir():
			below, err := walkFS(fsys, p)
			if err != nil {
				return nil, err
			}
			files = append(files, below...)
		case strings.HasSuffix(e.Name(), ".sigil"):
			files = append(files, p)
		}
	}
	return files, nil
}

// skipped reports whether Load leaves out the directory entry called name:
// one whose name starts with `.`, such as kubelet's `..data`.
func skipped(name string) bool {
	return strings.HasPrefix(name, ".")
}
