// Command gen writes schemes_gen.go: every scheme the library in this module
// supports, each classified by how its plugin reaches the network.
//
// It runs under `go generate` whenever a provider is added or upstream is
// merged, so a new plugin arrives as a reviewed diff, with nothing to hand-write. The
// classification is what lets plugins be enabled without reading each one:
// the server's egress filter (egress.go) sits in net/http's client, so it sees
// a plugin that sends over HTTP and nothing else. A plugin that opens its own
// sockets, or talks to the local desktop, must never be on by default.
//
// Classification is by static analysis of apprise-go itself. A scheme's
// plugin is the constructor targetBuilders maps it to, plus every method of
// the type that constructor returns. From those, every function referenced is
// followed: direct calls, closures, function values. Then the plugin is:
//
//	local    reaches os/exec, syscall or a D-Bus library
//	socket   reaches a raw dial or listen in net or crypto/tls, or a module
//	         known to open sockets (AMQP, XMPP)
//	unknown  reaches a third-party module not in reviewedModules, or cannot be
//	         resolved; never enabled
//	http     none of the above
//
// Calls through an interface are not followed: every plugin goes through the
// shared Sender dispatch, and following it would reach every plugin. A plugin
// that dials through an interface it holds would be misread as http, which is
// why a new dependency is unknown, not http, and why the diff is reviewed.
//
// policy.json overrides the result for a scheme; that is where a reviewer pins
// a call the analysis got wrong.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"os"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

const (
	module    = "github.com/unraid/apprise-go"
	notifyPkg = module + "/internal/notify"
)

// reviewedModules are third-party modules apprise-go uses that open no
// connection of their own. Reaching any other is "unknown" until reviewed.
var reviewedModules = []string{
	"github.com/gomarkdown/markdown",
	"github.com/ProtonMail/go-crypto",
	"github.com/cloudflare/circl",
	"golang.org/x/crypto",
	"golang.org/x/text",
	"golang.org/x/net/html",
	"golang.org/x/net/idna",
	"golang.org/x/net/publicsuffix",
	"gopkg.in/yaml.v3",
}

// socketModules open connections of their own.
var socketModules = []string{
	"github.com/rabbitmq/amqp091-go",
	"github.com/Azure/go-amqp",
	"mellium.im/xmpp",
	"mellium.im/sasl",
	"mellium.im/xmlstream",
	"golang.org/x/net/proxy",
}

// bypassed are apprise-go functions whose raw dialing the server switches
// off: httpClientForOptions returns http.DefaultClient's transport, the
// egress-filtered one, whenever it is set, so its own net.Dialer branch never
// runs. If upstream renames it, every HTTP plugin turns socket: noisy, and
// safe.
var bypassed = map[string]bool{
	notifyPkg + ".httpClientForOptions": true,
}

var rank = map[string]int{"http": 0, "socket": 1, "unknown": 2, "local": 3}

var constName = map[string]string{
	"http": "classHTTP", "socket": "classSocket", "unknown": "classUnknown", "local": "classLocal",
}

// isHTTPTransport reports whether t is net/http.Transport. A plugin that
// builds or clones its own transport dials with its own dialer, outside the
// egress filter, however it then sends.
func isHTTPTransport(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "net/http" && n.Obj().Name() == "Transport"
}

func main() {
	out := "schemes_gen.go"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}

	cfg := &packages.Config{Mode: packages.LoadAllSyntax | packages.NeedModule}
	pkgs, err := packages.Load(cfg, notifyPkg)
	if err != nil {
		fail("load: %v", err)
	}
	if packages.PrintErrors(pkgs) > 0 {
		fail("load %s: errors above", notifyPkg)
	}
	// The library is this module: its version is the upstream apprise-go
	// release the fork is based on, with our changes on top (+fork).
	moduleDir := pkgs[0].Module.Dir
	version := "v" + versionVar(moduleDir, "Version") + "+fork"
	apprise := versionVar(moduleDir, "UpstreamVersion")
	prog, ssaPkgs := ssautil.AllPackages(pkgs, ssa.InstantiateGenerics)
	prog.Build()
	notify := ssaPkgs[0]

	builders := targetBuilders(pkgs[0])
	if len(builders) == 0 {
		fail("no targetBuilders entries found in %s: the analysis needs updating", notifyPkg)
	}

	policy := readPolicy()
	classes := map[string]string{}
	why := map[string]string{}
	for scheme, ctor := range builders {
		if c, ok := policy[scheme]; ok {
			classes[scheme], why[scheme] = c, "policy.json"
			continue
		}
		fn := notify.Func(ctor)
		if fn == nil {
			classes[scheme], why[scheme] = "unknown", "constructor "+ctor+" not found"
			continue
		}
		classes[scheme], why[scheme] = classify(prog, fn)
	}

	// Every scheme apprise-go reports must have a builder; one without is a
	// change in how apprise-go dispatches, which this analysis has to follow.
	for _, s := range supportedSchemas(pkgs[0]) {
		if _, ok := classes[s]; !ok {
			classes[s], why[s] = "unknown", "no targetBuilders entry"
		}
	}
	for s := range policy {
		if _, ok := classes[s]; !ok {
			fmt.Fprintf(os.Stderr, "gen: policy.json overrides %q, which apprise-go %s no longer supports\n", s, version)
		}
	}

	schemes := make([]string, 0, len(classes))
	for s := range classes {
		schemes = append(schemes, s)
	}
	sort.Strings(schemes)

	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by internal/gen from %s %s (Apprise %s); DO NOT EDIT.\n\n", module, version, apprise)
	b.WriteString("package main\n\n")
	fmt.Fprintf(&b, "const appriseGoVersion = %q\n\n", version)
	b.WriteString("// appriseVersion is the caronc/apprise release the schemes follow.\n")
	fmt.Fprintf(&b, "const appriseVersion = %q\n\n", apprise)
	b.WriteString("var schemeClasses = map[string]schemeClass{\n")
	for _, s := range schemes {
		c := classes[s]
		fmt.Fprintf(&b, "\t%q: %s, // %s\n", s, constName[c], why[s])
	}
	b.WriteString("}\n")
	src, err := format.Source(b.Bytes())
	if err != nil {
		fail("format: %v", err)
	}
	if err := os.WriteFile(out, src, 0o644); err != nil { // #nosec G306 G703 -- generated Go source at the path go generate passes
		fail("%v", err)
	}

	byClass := map[string][]string{}
	for _, s := range schemes {
		byClass[classes[s]] = append(byClass[classes[s]], s)
	}
	fmt.Fprintf(os.Stderr, "apprise-go %s (Apprise %s): %d schemes\n", version, apprise, len(schemes))
	for _, c := range []string{"http", "socket", "local", "unknown"} {
		list := ""
		if c != "http" {
			list = strings.Join(byClass[c], " ")
		}
		fmt.Fprintf(os.Stderr, "  %-7s %3d %s\n", c, len(byClass[c]), list)
	}
}

// classify follows everything a plugin's constructor and methods reference,
// and returns the most dangerous class reached and what reached it.
func classify(prog *ssa.Program, ctor *ssa.Function) (string, string) {
	roots := []*ssa.Function{ctor}
	if res := ctor.Signature.Results(); res.Len() > 0 {
		t := res.At(0).Type()
		if _, isIface := t.Underlying().(*types.Interface); !isIface {
			roots = append(roots, methodsOf(prog, t)...)
		}
	}

	class, reason := "http", "no raw network or local access reached"
	seen := map[*ssa.Function]bool{}
	note := func(c, r string) {
		if rank[c] > rank[class] {
			class, reason = c, r
		}
	}
	var visit func(fn *ssa.Function)
	visit = func(fn *ssa.Function) {
		if fn == nil || seen[fn] {
			return
		}
		seen[fn] = true
		if bypassed[fn.String()] {
			return
		}
		if c, ok := sink(fn); ok {
			note(c, "reaches "+fn.String())
			return
		}
		if pkg := pkgPath(fn); !strings.HasPrefix(pkg, module) {
			// Only apprise-go's own code is followed. What it calls in the
			// standard library or a reviewed module was judged by sink at the
			// call: following further would find os reaching syscall, and
			// net/http reaching net.Dial, and call everything local.
			return
		}
		for _, anon := range fn.AnonFuncs {
			visit(anon)
		}
		for _, blk := range fn.Blocks {
			for _, instr := range blk.Instrs {
				if a, ok := instr.(*ssa.Alloc); ok && isHTTPTransport(a.Type()) {
					note("socket", "builds its own net/http.Transport in "+fn.String())
				}
				if call, ok := instr.(ssa.CallInstruction); ok {
					if callee := call.Common().StaticCallee(); callee != nil {
						visit(callee)
					}
				}
				for _, op := range instr.Operands(nil) {
					if op == nil || *op == nil {
						continue
					}
					if f, ok := (*op).(*ssa.Function); ok {
						visit(f)
					}
				}
			}
		}
	}
	for _, r := range roots {
		visit(r)
	}
	return class, reason
}

// sink reports whether fn is itself a point of raw network, local or
// unreviewed access, and which.
func sink(fn *ssa.Function) (string, bool) {
	pkg := pkgPath(fn)
	name := fn.Name()
	recv := ""
	if fn.Signature.Recv() != nil {
		recv = types.TypeString(fn.Signature.Recv().Type(), func(p *types.Package) string { return p.Name() })
	}
	switch {
	case pkg == "os/exec", pkg == "syscall", strings.HasPrefix(pkg, "golang.org/x/sys"),
		strings.Contains(pkg, "dbus"), pkg == "log/syslog", pkg == "plugin",
		pkg == "os" && strings.HasPrefix(name, "StartProcess"):
		return "local", true
	case pkg == "net/smtp", pkg == "net/rpc", strings.HasPrefix(pkg, "net/rpc/"):
		return "socket", true
	case pkg == "net/http" && strings.Contains(recv, "Transport") && name == "Clone":
		return "socket", true
	case pkg == "net" && (strings.HasPrefix(name, "Dial") || strings.HasPrefix(name, "Listen") ||
		strings.Contains(recv, "Dialer") || strings.Contains(recv, "ListenConfig")):
		return "socket", true
	case pkg == "crypto/tls" && (strings.HasPrefix(name, "Dial") || strings.Contains(recv, "Dialer")):
		return "socket", true
	}
	for _, m := range socketModules {
		if pkg == m || strings.HasPrefix(pkg, m+"/") {
			return "socket", true
		}
	}
	if pkg != "" && !strings.HasPrefix(pkg, module) && !isStdlib(pkg) {
		for _, m := range reviewedModules {
			if pkg == m || strings.HasPrefix(pkg, m+"/") {
				return "", false
			}
		}
		return "unknown", true
	}
	return "", false
}

// methodsOf is every method of t and *t.
func methodsOf(prog *ssa.Program, t types.Type) []*ssa.Function {
	base := t
	if p, ok := t.(*types.Pointer); ok {
		base = p.Elem()
	}
	var out []*ssa.Function
	for _, typ := range []types.Type{base, types.NewPointer(base)} {
		ms := prog.MethodSets.MethodSet(typ)
		for i := 0; i < ms.Len(); i++ {
			if f := prog.MethodValue(ms.At(i)); f != nil {
				out = append(out, f)
			}
		}
	}
	return out
}

func pkgPath(fn *ssa.Function) string {
	if fn.Pkg != nil {
		return fn.Pkg.Pkg.Path()
	}
	if o := fn.Object(); o != nil && o.Pkg() != nil {
		return o.Pkg().Path()
	}
	if o := fn.Origin(); o != nil && o != fn {
		return pkgPath(o)
	}
	if p := fn.Parent(); p != nil {
		return pkgPath(p)
	}
	return ""
}

func isStdlib(pkg string) bool {
	first, _, _ := strings.Cut(pkg, "/")
	return !strings.Contains(first, ".")
}

// targetBuilders reads the scheme → constructor table from the syntax of
// `var targetBuilders = map[string]buildTargetFunc{"x": func(p) { return NewX(p) }}`.
func targetBuilders(pkg *packages.Package) map[string]string {
	out := map[string]string{}
	eachMapLiteral(pkg, func(name string) bool { return name == "targetBuilders" }, func(key string, v ast.Expr) {
		out[key] = calledName(v)
	})
	return out
}

// supportedSchemas is every scheme the package's registry maps declare (the
// set apprise.SupportedSchemas reports).
func supportedSchemas(pkg *packages.Package) []string {
	var out []string
	// UnsupportedSchemas lists the known gaps: upstream schemes with no
	// implementation, which must not appear as schemes at all.
	eachMapLiteral(pkg, func(name string) bool { return strings.HasSuffix(name, "Schemas") && name != "UnsupportedSchemas" }, func(key string, _ ast.Expr) {
		out = append(out, key)
	})
	return out
}

// eachMapLiteral calls fn for every string-keyed entry of a package-level
// `var <name> = map[string]...{...}` whose name matches.
func eachMapLiteral(pkg *packages.Package, match func(string) bool, fn func(string, ast.Expr)) {
	for _, f := range pkg.Syntax {
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				if len(vs.Names) != 1 || !match(vs.Names[0].Name) || len(vs.Values) != 1 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, el := range lit.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if key, ok := kv.Key.(*ast.BasicLit); ok && key.Kind == token.STRING {
						fn(strings.Trim(key.Value, `"`), kv.Value)
					}
				}
			}
		}
	}
}

// calledName is the function a builder entry hands off to: NewX in
// func(p) { return NewX(p) }, or the identifier itself.
func calledName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.FuncLit:
		name := ""
		ast.Inspect(v.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && name == "" {
				if id, ok := call.Fun.(*ast.Ident); ok {
					name = id.Name
					return false
				}
			}
			return true
		})
		return name
	}
	return ""
}

func readPolicy() map[string]string {
	raw, err := os.ReadFile("policy.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		fail("policy.json: %v", err)
	}
	var doc struct {
		Overrides map[string]struct {
			Class  string `json:"class"`
			Reason string `json:"reason"`
		} `json:"overrides"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		fail("policy.json: %v", err)
	}
	out := map[string]string{}
	for s, o := range doc.Overrides {
		if _, ok := rank[o.Class]; !ok {
			fail("policy.json: %s: unknown class %q", s, o.Class)
		}
		if o.Reason == "" {
			fail("policy.json: %s: an override needs a reason", s)
		}
		out[s] = o.Class
	}
	return out
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "gen: "+f+"\n", a...)
	os.Exit(1)
}

// versionVar reads a version variable from the library's internal/version:
// Version (the apprise-go release the fork is based on) or UpstreamVersion
// (the Apprise release it follows).
func versionVar(dir, name string) string {
	src, err := os.ReadFile(dir + "/internal/version/version.go") // #nosec G304 -- this module's own source
	if err != nil {
		fail("internal/version: %v", err)
	}
	m := regexp.MustCompile(`(?m)^var ` + name + ` = "([^"]+)"`).FindSubmatch(src)
	if m == nil {
		fail("internal/version has no %s", name)
	}
	return string(m[1])
}
