// Package lint finds the patterns `sigil check` warns about: code that
// compiles and does what it says, but probably not what its author meant.
// Each lint has a name, a default level, and a place in the lint reference
// https://sigil.specht-labs.de/reference/lints/, which describes when it fires.
//
// [Run] lints only the documents that checked cleanly, because the lints
// read what the checker recorded about each one in its check.Info. The
// lints are:
//
//   - unused-import: a `use` binds a name nothing reads or invokes.
//   - shadowed-kind-name: a document keeps a name the kind has since given
//     to an input, host function, decision, enum or enum value.
//   - unused-let: a private let is never read.
//   - gated-assert: a policy holding asserts, directly or through its own
//     invocations, is invoked under `when` or in a match arm and the host
//     doesn't require it.
//   - gated-deny: the same for a policy holding constructors of the
//     decision a `collect one` kind ranks highest.
//   - duplicate-invocation: a policy is invoked twice with the same
//     arguments, in any order, other than in two arms of one match.
//   - similar-reason: a reason a policy declares on an open decision is
//     one edit away from another reason of the decision.
//   - shared-reason: every constructor a policy has of an open decision,
//     three or more, gives the same reason.
//   - qualified-imports: a selective import is used. Off by default.
//   - path-matches-name: a document's name doesn't match its file's path.
//     Off by default.
//
// A repository sets each lint's [Level] in its configuration file
// (sigil.yaml, sigil.json or sigil.toml), which the CLI reads into
// [Options.Levels].
package lint

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/spechtlabs/sigil/internal/ast"
	"github.com/spechtlabs/sigil/internal/bundle"
	"github.com/spechtlabs/sigil/internal/diag"
	"github.com/spechtlabs/sigil/internal/kind"
	"github.com/spechtlabs/sigil/internal/types"
)

// Levels a lint can be set to.
const (
	Off   Level = iota // not reported
	Warn               // reported as a warning, which doesn't fail the check
	Error              // reported as an error, which fails the check
)

// Lint names, as findings, `sigil check` output and the configuration file
// spell them.
const (
	UnusedImport        = "unused-import"
	ShadowedKindName    = "shadowed-kind-name"
	UnusedLet           = "unused-let"
	GatedAssert         = "gated-assert"
	GatedDeny           = "gated-deny"
	DuplicateInvocation = "duplicate-invocation"
	SimilarReason       = "similar-reason"
	SharedReason        = "shared-reason"
	QualifiedImports    = "qualified-imports"
	PathMatchesName     = "path-matches-name"
)

// All lists every lint with its default level and when it fires, in the
// order the CLI reference documents them. Callers must not modify it.
var All = []Lint{
	{Name: UnusedImport, Default: Warn, Summary: "A `use` binds a name nothing reads or invokes."},
	{Name: ShadowedKindName, Default: Warn, Summary: "A document keeps a name the kind has since given to an input, host function, decision, enum or enum value."},
	{Name: UnusedLet, Default: Warn, Summary: "A private let is never read."},
	{Name: GatedAssert, Default: Warn, Summary: "A policy holding asserts, directly or through its own invocations, is invoked under `when` or in a match arm and isn't required."},
	{Name: GatedDeny, Default: Warn, Summary: "A policy holding constructors of the decision a `collect one` kind ranks highest is invoked under `when` or in a match arm and isn't required."},
	{Name: DuplicateInvocation, Default: Warn, Summary: "A policy is invoked twice with the same arguments, in any order, other than in two arms of one match."},
	{Name: SimilarReason, Default: Warn, Summary: "A reason a policy declares on an open decision is one edit away from another reason of the decision."},
	{Name: SharedReason, Default: Warn, Summary: "Every constructor a policy has of an open decision, three or more, gives the same reason."},
	{Name: QualifiedImports, Default: Off, Summary: "A selective import is used."},
	{Name: PathMatchesName, Default: Off, Summary: "A document's name doesn't match its file's path."},
}

// Level is how a lint is reported: not at all, as a warning, or as an
// error that fails `sigil check`.
type Level int

// Lint is one lint, its default level and when it fires.
type Lint struct {
	Name    string
	Summary string // when it fires, in one sentence, for the configuration file's schema
	Default Level
}

// Finding is one lint report. The embedded diagnostic carries the
// position, message and help; its Code is the lint's name and its
// Severity follows Level.
type Finding struct {
	*diag.Error
	Lint  string // the lint's name
	Level Level  // Warn or Error, never Off
}

// Options configures [Run].
type Options struct {
	Kind *kind.Kind // the kind the bundle was checked against; required
	// Levels overrides the default level of the lints it names. An unknown
	// name has no effect here; loading the configuration file rejects one.
	Levels map[string]Level
	// Required names the policies the host requires, which may be gated
	// without gated-assert or gated-deny firing: a host rejects a gated
	// required policy anyway.
	Required []string
}

// Names lists every lint's name, in the order of [All].
func Names() []string {
	names := make([]string, len(All))
	for i, l := range All {
		names[i] = l.Name
	}
	return names
}

// ParseLevel reads a level as a configuration spells it: `off`, `warn` or
// `error`. It reports false for anything else, such as `Warn`.
func ParseLevel(s string) (Level, bool) {
	switch s {
	case "off":
		return Off, true
	case "warn":
		return Warn, true
	case "error":
		return Error, true
	}
	return Off, false
}

// Run lints the bundle's own documents that checked cleanly, and returns
// the findings of every lint that isn't off, sorted by file and position.
// It doesn't modify the bundle.
func Run(b *bundle.Bundle, o Options) []Finding {
	l := &linter{b: b, o: o, contains: map[string]*contents{}}
	for _, d := range b.Documents() {
		if !d.Clean() {
			continue
		}
		l.doc(d)
	}
	sort.SliceStable(l.out, func(i, j int) bool {
		a, c := l.out[i], l.out[j]
		if a.File != c.File {
			return a.File < c.File
		}
		return a.Pos.Offset < c.Pos.Offset
	})
	return l.out
}

// String implements [fmt.Stringer]. It returns the level as a
// configuration spells it, and "off" for an unknown level.
func (lv Level) String() string {
	switch lv {
	case Warn:
		return "warn"
	case Error:
		return "error"
	}
	return "off"
}

// linter is one Run.
type linter struct {
	b        *bundle.Bundle
	contains map[string]*contents // by policy name, computed on first use
	o        Options
	out      []Finding
}

// contents is what a policy holds, directly or through the policies it
// invokes.
type contents struct {
	asserts bool
	denies  bool
}

// level returns the configured level of a lint.
func (l *linter) level(name string) Level {
	if lv, ok := l.o.Levels[name]; ok {
		return lv
	}
	for _, lint := range All {
		if lint.Name == name {
			return lint.Default
		}
	}
	return Off
}

// reportf records a finding if its lint isn't off.
func (l *linter) reportf(lint string, d *bundle.Document, at ast.Node, help, format string, args ...any) {
	lv := l.level(lint)
	if lv == Off {
		return
	}
	sev := diag.SeverityWarning
	if lv == Error {
		sev = diag.SeverityError
	}
	l.out = append(l.out, Finding{
		Error: &diag.Error{File: d.File, Doc: d.Name, Pos: at.Pos(), End: at.End(), Msg: fmt.Sprintf(format, args...), Help: help, Code: lint, Severity: sev},
		Lint:  lint,
		Level: lv,
	})
}

// doc runs every lint over one document.
func (l *linter) doc(d *bundle.Document) {
	var uses []*ast.UseStmt
	var stmts []ast.Stmt
	var header ast.Node
	switch n := d.Node.(type) {
	case *ast.PolicyDoc:
		uses, stmts, header = n.Uses, n.Stmts, n.Name
	case *ast.ModuleDoc:
		uses, header = n.Uses, n.Name
		for _, let := range n.Lets {
			stmts = append(stmts, let)
		}
	default:
		return
	}
	l.unusedImports(d, uses)
	l.qualifiedImports(d, uses)
	l.unusedLets(d, stmts)
	l.shadows(d)
	l.invocations(d, stmts)
	l.reasons(d, stmts)
	l.pathMatchesName(d, header)
}

// unusedImports reports imports nothing reads or invokes. A whole import
// is read through its qualifier, `common.owns`, and a selective one
// through the name it binds, so the two are told apart when a document
// imports one document both ways.
func (l *linter) unusedImports(d *bundle.Document, uses []*ast.UseStmt) {
	qualified := map[string]bool{} // docs read through a qualifier
	bound := map[string]bool{}     // local names of selectively imported lets that are read
	for x, rd := range d.Info.Reads {
		switch x := x.(type) {
		case *ast.SelectorExpr:
			qualified[rd.Doc] = true
		case *ast.Ident:
			bound[x.Name] = true
		}
	}
	invoked := map[string]bool{}
	for _, target := range d.Info.Invocations {
		invoked[target] = true
	}
	for _, u := range uses {
		path := u.Path.String()
		if u.Items == nil && !qualified[path] && !invoked[path] {
			l.reportf(UnusedImport, d, u, "remove the import, or use what it binds",
				"%s is imported but never used", path)
		}
		for _, item := range u.Items {
			name, at := item.Name.Name, ast.Node(item.Name)
			if item.Alias != nil {
				name, at = item.Alias.Name, item.Alias
			}
			if bound[name] {
				continue
			}
			l.reportf(UnusedImport, d, at, "remove it from the import list",
				"%s is imported from %s but never used", name, path)
		}
	}
}

func (l *linter) qualifiedImports(d *bundle.Document, uses []*ast.UseStmt) {
	for _, u := range uses {
		if u.Items == nil {
			continue
		}
		last := u.Path.Parts[len(u.Path.Parts)-1].Name
		l.reportf(QualifiedImports, d, u, fmt.Sprintf("import the whole document, `use %s`, and qualify each name, `%s.%s`", u.Path, last, u.Items[0].Name.Name),
			"selective import of %s", u.Path)
	}
}

// unusedLets reports private lets nothing in the document reads. Names
// in a document are unique and nothing shadows, so a let is read when
// its name appears as an identifier anywhere in an expression.
func (l *linter) unusedLets(d *bundle.Document, stmts []ast.Stmt) {
	var lets []*ast.LetStmt
	seen := map[string]bool{}
	walkStmts(stmts, func(s ast.Stmt) {
		if let, ok := s.(*ast.LetStmt); ok {
			lets = append(lets, let)
		}
		eachExpr(d, s, func(x ast.Expr) { names(x, seen) })
	})
	for _, let := range lets {
		if !let.Pub && !seen[let.Name.Name] {
			l.reportf(UnusedLet, d, let.Name, "remove the let, or read it; a private let can't be imported",
				"let %s is never read", let.Name.Name)
		}
	}
}

// shadows reports the document names the checker let a document keep
// although the kind has since given them to an input, host function,
// decision, enum or enum value.
func (l *linter) shadows(d *bundle.Document) {
	for _, id := range d.Info.Shadows {
		what := "name"
		switch enums := l.o.Kind.EnumsWith(id.Name); {
		case l.o.Kind.Input(id.Name) != nil:
			what = "input"
		case l.o.Kind.Func(id.Name) != nil:
			what = "host function"
		case l.o.Kind.Decision(id.Name) != nil:
			what = "decision"
		case l.o.Kind.Enum(id.Name) != nil:
			what = "enum"
		case len(enums) > 0:
			names := make([]string, len(enums))
			for i, e := range enums {
				names[i] = e.Name
			}
			what = strings.Join(names, " and ") + " value"
		}
		l.reportf(ShadowedKindName, d, id,
			fmt.Sprintf("the kind's %s is out of reach here; rename %s and raise the document's pin to %s@%d", what, id.Name, l.o.Kind.Name, l.o.Kind.Version),
			"%s shadows the kind's %s %s, added after the version this document pins", id.Name, what, id.Name)
	}
}

// invocations reports gated invocations of policies with asserts or
// denies, and invocations that repeat an earlier one exactly.
func (l *linter) invocations(d *bundle.Document, stmts []ast.Stmt) {
	if len(d.Info.Invocations) == 0 {
		return // most documents invoke nothing, and need no map of what they did
	}
	l.invocationsIn(d, stmts, "", map[string]*ast.CallStmt{})
}

// Where a gated invocation stands, as a finding says it.
const (
	underWhen = "under `when`"
	inArm     = "in a match arm"
)

// invocationsIn checks the invocations among stmts; gate says what gates
// them, a `when` or a match arm, and is empty at the top level. seen
// holds the document's invocations so far by callee and arguments.
func (l *linter) invocationsIn(d *bundle.Document, stmts []ast.Stmt, gate string, seen map[string]*ast.CallStmt) {
	for _, s := range stmts {
		switch s := s.(type) {
		case *ast.WhenStmt:
			l.invocationsIn(d, s.Body, underWhen, seen)
		case *ast.MatchStmt:
			l.armInvocations(d, s, seen)
		case *ast.CallStmt:
			target, ok := d.Info.Invocations[s]
			if !ok {
				continue
			}
			key := target + "(" + args(s) + ")"
			if first, dup := seen[key]; dup {
				l.reportf(DuplicateInvocation, d, s,
					fmt.Sprintf("the first is on line %d; every rule it holds already fires once, so remove one, or change its arguments", first.Pos().Line),
					"%s is invoked twice with the same arguments", target)
			} else {
				seen[key] = s
			}
			if gate != "" && !slices.Contains(l.o.Required, target) {
				l.gated(d, s, target, gate)
			}
		}
	}
}

// armInvocations checks the invocations in the arms of a match. Only one
// arm applies, so an invocation doesn't repeat one in another arm of the
// same match; each arm is compared with what came before the match, and
// what the arms invoke counts as seen after it.
func (l *linter) armInvocations(d *bundle.Document, s *ast.MatchStmt, seen map[string]*ast.CallStmt) {
	added := map[string]*ast.CallStmt{}
	for _, arm := range s.Arms {
		local := maps.Clone(seen)
		l.invocationsIn(d, arm.Body, inArm, local)
		for key, call := range local {
			if _, before := seen[key]; before {
				continue
			}
			if first, ok := added[key]; !ok || call.Pos().Offset < first.Pos().Offset {
				added[key] = call
			}
		}
	}
	maps.Copy(seen, added)
}

// gated reports a gated invocation of a policy that holds asserts or
// denies. gate says what gates it.
func (l *linter) gated(d *bundle.Document, s *ast.CallStmt, target, gate string) {
	while := "while the condition holds"
	if gate == inArm {
		while = "when that arm applies"
	}
	c := l.contents(target)
	if c.asserts {
		l.reportf(GatedAssert, d, s, "its asserts only run "+while+"; invoke it at the top level, or have the host require it",
			"%s holds asserts and is invoked %s", target, gate)
	}
	if c.denies {
		deny := l.o.Kind.Precedence[0]
		l.reportf(GatedDeny, d, s, fmt.Sprintf("its %s rules only fire %s; invoke it at the top level, or have the host require it", deny, while),
			"%s holds %s rules and is invoked %s", target, deny, gate)
	}
}

// contents computes what a policy holds, through its invocations too.
// A deny is a constructor of the decision a `collect one` kind ranks
// highest; a kind without a ranking has none.
func (l *linter) contents(name string) *contents {
	if c, ok := l.contains[name]; ok {
		return c
	}
	c := &contents{}
	l.contains[name] = c // an invocation cycle is a compile error; this just stops the walk
	d := l.b.Document(name)
	if d == nil || d.Info == nil {
		return c
	}
	doc, ok := d.Node.(*ast.PolicyDoc)
	if !ok {
		return c
	}
	walkStmts(doc.Stmts, func(s ast.Stmt) { l.addContents(c, d, s) })
	return c
}

// addContents records what one statement of the document d adds to c.
func (l *linter) addContents(c *contents, d *bundle.Document, s ast.Stmt) {
	switch s := s.(type) {
	case *ast.AssertStmt:
		c.asserts = true
	case *ast.CallStmt:
		if dec, ok := d.Info.Constructors[s]; ok && dec.Name == l.deny() {
			c.denies = true
		}
		if target, ok := d.Info.Invocations[s]; ok {
			inner := l.contents(target)
			c.asserts = c.asserts || inner.asserts
			c.denies = c.denies || inner.denies
		}
	}
}

// deny returns the decision gated-deny guards: the highest-ranked of a
// `collect one` kind, or "" for a kind without one.
func (l *linter) deny() string {
	if l.o.Kind.Collect == kind.CollectOne && len(l.o.Kind.Precedence) > 0 {
		return l.o.Kind.Precedence[0]
	}
	return ""
}

// reasonUse is one place a document names a reason of an open decision
// that the decision doesn't declare: a constructor's `reason:`, or a
// `decision.reason` or `outcome.decision.reason` in an expression.
type reasonUse struct {
	d  *kind.Decision
	id *ast.Ident
}

// reasons runs the lints on the reasons a document declares by using
// them, which only an open decision lets it.
func (l *linter) reasons(d *bundle.Document, stmts []ast.Stmt) {
	if !slices.ContainsFunc(l.o.Kind.Decisions, func(dec *kind.Decision) bool { return dec.Open }) {
		return
	}
	var uses []reasonUse
	given := map[string][]*ast.Ident{} // the reason of each constructor of an open decision, by decision, in source order
	add := func(dec *kind.Decision, id *ast.Ident) {
		if dec != nil && dec.Open && !dec.HasReason(id.Name) {
			uses = append(uses, reasonUse{d: dec, id: id})
		}
	}
	construct := func(dec *kind.Decision, id *ast.Ident) {
		add(dec, id)
		if dec != nil && dec.Open {
			given[dec.Name] = append(given[dec.Name], id)
		}
	}
	walkStmts(stmts, func(s ast.Stmt) {
		if call, ok := s.(*ast.CallStmt); ok {
			if id := d.Info.Reasons[call]; id != nil {
				construct(d.Info.Constructors[call], id)
			}
		}
		eachExpr(d, s, func(x ast.Expr) {
			ast.Inspect(x, func(e ast.Expr) bool {
				if sel, ok := e.(*ast.SelectorExpr); ok {
					add(l.reasonRef(d, sel), sel.Sel)
				}
				return true
			})
		})
	})
	sort.SliceStable(uses, func(i, j int) bool { return uses[i].id.Pos().Offset < uses[j].id.Pos().Offset })
	l.similarReasons(d, uses)
	l.sharedReasons(d, given)
}

// reasonRef returns the decision whose reason the selector x names in an
// expression: `route.pinned`, a decision value, or `outcome.route.pinned`,
// the candidates narrowed to one reason. It returns nil for any other
// selector, such as a candidate's payload field.
func (l *linter) reasonRef(d *bundle.Document, x *ast.SelectorExpr) *kind.Decision {
	switch recv := x.X.(type) {
	case *ast.Ident:
		if d.Info.Types[x] == types.Decision {
			return l.o.Kind.Decision(recv.Name)
		}
	case *ast.SelectorExpr:
		if _, ok := recv.X.(*ast.Outcome); !ok {
			return nil
		}
		// The narrowed list keeps the type of the list it narrows; a
		// payload field read off the list is an error the checker
		// reported, so the document isn't here.
		if dec := l.o.Kind.Decision(recv.Sel.Name); dec != nil && dec.Field(x.Sel.Name) == nil && x.Sel.Name != "reason" {
			return dec
		}
	}
	return nil
}

// similarReasons reports each reason a document declares that is one
// edit away from a reason its decision declares, or from another the
// document gave the decision first: on an open decision a misspelled
// reason compiles, as a reason of its own. Each name is reported once,
// where it first appears.
func (l *linter) similarReasons(d *bundle.Document, uses []reasonUse) {
	type seen struct {
		name string
		line int
	}
	first := map[string][]seen{} // the document's own reasons so far, by decision
	for _, u := range uses {
		name, dec := u.id.Name, u.d
		known := first[dec.Name]
		if slices.ContainsFunc(known, func(s seen) bool { return s.name == name }) {
			continue
		}
		first[dec.Name] = append(known, seen{name: name, line: u.id.Pos().Line})
		why := fmt.Sprintf("%s takes any reason, so a misspelled one compiles as a reason of its own", dec.Name)
		if i := slices.IndexFunc(dec.Reasons, func(r string) bool { return oneEdit(name, r) }); i >= 0 {
			l.reportf(SimilarReason, d, u.id, fmt.Sprintf("did you mean `%s`? %s, which ranks below every reason %s declares", dec.Reasons[i], why, dec.Name),
				"reason %s is one edit away from %s, which %s declares", name, dec.Reasons[i], dec.Name)
			continue
		}
		if i := slices.IndexFunc(known, func(s seen) bool { return oneEdit(name, s.name) }); i >= 0 {
			l.reportf(SimilarReason, d, u.id, fmt.Sprintf("did you mean `%s`? %s", known[i].name, why),
				"reason %s is one edit away from %s, a reason of %s on line %d", name, known[i].name, dec.Name, known[i].line)
		}
	}
}

// sharedReasonMin is how many constructors of one decision a policy needs
// before one reason on all of them is reported: two rules that mean the
// same thing share a reason by design, and a third makes it a pattern.
const sharedReasonMin = 3

// sharedReasons reports each open decision whose constructors in the
// document, three or more, all give one reason. The decision takes any
// reason so that each rule can say why it exists; one reason on every
// rule tells the host, the trace and a metric nothing about which rule
// decided. A closed decision is left alone: the kind chose its reasons,
// and may have declared only one. given holds the reasons by decision.
func (l *linter) sharedReasons(d *bundle.Document, given map[string][]*ast.Ident) {
	for _, dec := range l.o.Kind.Decisions {
		ids := given[dec.Name]
		if len(ids) < sharedReasonMin || slices.ContainsFunc(ids, func(id *ast.Ident) bool { return id.Name != ids[0].Name }) {
			continue
		}
		l.reportf(SharedReason, d, ids[0],
			fmt.Sprintf("%s takes any reason, so give each rule its own, one that says why the rule exists; the result then tells the rules apart", dec.Name),
			"all %d %s constructors in %s give the reason %s", len(ids), dec.Name, d.Name, ids[0].Name)
	}
}

// oneEdit reports whether a and b are two names an author most likely
// meant as one: a single insertion, deletion, substitution or swap of
// adjacent letters apart, or apart in case alone. Names that count something
// off, `tier1` and `tier2` or `zone_a` and `zone_b`, are a series rather
// than a typo, and names under four letters are too short to tell.
func oneEdit(a, b string) bool {
	if a == b || min(len(a), len(b)) < 4 || diag.Distance(a, b) > 1 {
		return false
	}
	return !series(a, b)
}

// series reports whether a and b differ in one character that numbers or
// letters them: a digit, or a letter that is a word of its own between
// underscores.
func series(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	at := -1
	for i := range len(a) {
		if a[i] == b[i] {
			continue
		}
		if at >= 0 {
			return false // a swap of adjacent letters
		}
		at = i
	}
	if at < 0 {
		return false
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	if digit(a[at]) && digit(b[at]) {
		return true
	}
	alone := (at == 0 || a[at-1] == '_') && (at == len(a)-1 || a[at+1] == '_')
	return alone
}

func (l *linter) pathMatchesName(d *bundle.Document, header ast.Node) {
	if d.File == "" || strings.HasPrefix(d.File, "<") {
		return // stdin has no path
	}
	want := strings.ReplaceAll(d.Name, ".", "/") + ".sigil"
	if diag.PathMatches(strings.TrimPrefix(d.File, "./"), d.Name) {
		return
	}
	l.reportf(PathMatchesName, d, header, fmt.Sprintf("move it to %s, or rename it to match its file", want),
		"%s is in %s, not in a file named after it", d.Name, d.File)
}

// walkStmts calls fn for every statement, descending into `when` bodies
// and the arms of a match.
func walkStmts(stmts []ast.Stmt, fn func(ast.Stmt)) {
	for _, s := range stmts {
		fn(s)
		walkStmts(ast.Nested(s), fn)
	}
}

// eachExpr calls fn with each expression a statement of d reads names in,
// not those of the statements in its body, skipping the ones it doesn't
// have. A constructor's `reason:` names one of its decision's reasons,
// which are outside the document's namespace, so it reads nothing.
func eachExpr(d *bundle.Document, s ast.Stmt, fn func(ast.Expr)) {
	visit := func(xs ...ast.Expr) {
		for _, x := range xs {
			if x != nil {
				fn(x)
			}
		}
	}
	switch s := s.(type) {
	case *ast.LetStmt:
		visit(s.Value)
	case *ast.ParamStmt:
		visit(s.Default, s.Min, s.Max)
	case *ast.WhenStmt:
		visit(s.Cond)
	case *ast.MatchStmt:
		visit(s.Subject)
		for _, arm := range s.Arms {
			visit(arm.Pattern, arm.Guard)
		}
	case *ast.AssertStmt:
		visit(s.Cond)
	case *ast.CallStmt:
		_, constructor := d.Info.Constructors[s]
		if !constructor {
			visit(s.Positional)
		}
		for _, a := range s.Args {
			if !constructor || a.Name.Name != "reason" {
				visit(a.Value)
			}
		}
	}
}

// names records every identifier x reads, leaving out field names after
// a dot, which name fields rather than bindings.
func names(x ast.Expr, seen map[string]bool) {
	ast.Inspect(x, func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.Ident:
			seen[e.Name] = true
		case *ast.SelectorExpr:
			names(e.X, seen)
			return false
		}
		return true
	})
}

// args renders an invocation's arguments in a canonical order, so two
// calls that differ only in argument order compare equal.
func args(s *ast.CallStmt) string {
	parts := make([]string, len(s.Args))
	for i, a := range s.Args {
		parts[i] = a.Name.Name + ": " + ast.Sprint(a.Value)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}
