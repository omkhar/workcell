// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
)

// envAST reads a file of a bundle as a syntax tree: the variables that a
// binding, an assignment or an import in any scope gives process.env (or the
// global object or process, whose .process or .env it is), at each use that
// scopes resolve to them, and the helpers, functions with a plain parameter
// that is a key of such an object (env[k], k in env, Object.hasOwn(env, k),
// Reflect.get(env, k)), one hop deep; a private name (#read) is a variable,
// and __name(fn, "name") is fn. The tree has the offsets of its literals
// only, so a use takes the place of the next identifier of its name after the
// literal before it, when each stretch between literals holds as many of them
// as the tree has uses, or is unsure. A file the parser refuses (one past its
// 1000 nested expressions, say) is one unsure entry by a hash of its text.
type envAST struct {
	buf         []byte
	base        uintptr
	second, bad bool
	top         *js.Scope
	kinds       map[*js.Var]int       // a bit for each envKind a variable may hold
	flows       map[*js.Var][]*js.Var // each variable that may get what a variable holds
	steps       map[*js.Var][]envStep
	imports     map[string]int // the envKind of each name an import of process binds
	keyed       []envKeyed
	ofs         map[js.IExpr]envOf  // what of found for a node
	props       map[envProp]*js.Var // what a property or a function's return holds
	propReads   []envPropRead
	named       *js.Var              // the holder of this.p, and of p by name alone
	global      *js.Var              // the holder of globalThis.p, window.p, global.p and self.p
	self        *js.Var              // the object literal whose method this is, if any
	thises      map[*js.Var]*js.Var  // that of const that = this, and the holder of this there
	copies      map[js.IExpr]*js.Var // what a copy a pattern takes keys of holds: {A} = {...process.env}
	names       []envRef             // the keys such patterns take, "" for a computed one
	close       js.IExpr             // the read in groups before a property: (getEnv()).X
	closes      int
	fn          envFn // the function whose body this is
	params      map[*js.Var]envParam
	writes      map[*js.Var]int
	imported    map[string]bool // names an import binds, which are no constants
	values      map[*js.Var]string
	arrays      map[*js.Var][]string // a variable bound once to an array of strings
	helpers     map[envFn][]int
	want        map[string]bool
	refs        []envRef
	pending     map[string][]int
	reads       []int
	prev        int
	keys        [][2]int // a ref and the index of its value in strs
	strs        []string
	calls       []envASTCall
	load        string // a load that envLoadCheck refuses
	sites       []envSite
}

// envFn is a function: the variable bound to it, or its property name.
type envFn struct {
	v    *js.Var
	name string
}

type envParam struct {
	fn  envFn
	arg int
}

// envKeyed is a key p of an object o.
type envKeyed struct {
	o envOf
	p *js.Var
}

// The kinds of object that lead to process.env: global.process.env.
const (
	envKindGlobal = 1 + iota
	envKindProcess
	envKindEnv
)

// envOf is what an expression holds: kind k, or, with v set, kind k when v
// holds kind k-steps, steps of .process and .env after v; with no steps,
// what v holds, or with p set, what its property p holds.
type envOf struct {
	k, steps int
	v        *js.Var
	p        string
}

// envProp is a property name of a variable (named for this.name, or a name
// alone), or with name "f()" or "()", what a function returns.
type envProp struct {
	v    *js.Var
	name string
}

// envPropRead is a variable that gets what a property holds.
type envPropRead struct {
	key envProp
	to  *js.Var
}

// envStep is a variable to that gets kind k when a variable holds kind from.
type envStep struct {
	from, k int
	to      *js.Var
}

// envRef is a use of a variable whose place envAST finds: at is -1 until found.
type envRef struct {
	name         string
	at, gap      int
	member, call bool // a property name after a dot; a call, read to its )
	alone        bool // matched by its name alone
	close        int  // the groups it closes: (getEnv()).X
}

type envASTCall struct {
	fn       envFn
	ref, at  int // the callee: a ref, or the offset of a property name
	optional bool
	args     []js.Arg
	places   []int
}

const (
	envRoleRead = iota
	envRoleBind
	envRoleFlow
)

// envAssignOps are the assignment operators; the first four may store their value.
var envAssignOps = []js.TokenType{js.EqToken, js.OrEqToken, js.NullishEqToken, js.AndEqToken, js.AddEqToken, js.SubEqToken, js.MulEqToken, js.ExpEqToken, js.DivEqToken, js.ModEqToken, js.LtLtEqToken, js.GtGtEqToken, js.GtGtGtEqToken, js.BitAndEqToken, js.BitOrEqToken, js.BitXorEqToken}

func envRoot(v *js.Var) *js.Var {
	for v.Link != nil {
		v = v.Link
	}
	return v
}

func envUnwrap(e js.IExpr) js.IExpr {
	for {
		switch n := e.(type) {
		case *js.GroupExpr:
			e = n.X
		case *js.CommaExpr:
			e = n.List[len(n.List)-1]
		default:
			return e
		}
	}
}

// envLiteralString returns the text of a string literal or a plain template.
func envLiteralString(e js.IExpr) (string, bool) {
	switch n := e.(type) {
	case *js.LiteralExpr:
		if n.TokenType == js.StringToken && !slices.Contains(n.Data, '\\') {
			return string(n.Data[1 : len(n.Data)-1]), true
		}
	case *js.TemplateExpr:
		if n.Tag == nil && len(n.List) == 0 && !slices.Contains(n.Tail, '\\') {
			return string(n.Tail[1 : len(n.Tail)-1]), true
		}
	}
	return "", false
}

// envName returns the text of a literal, as a name after a dot is.
func envName(e js.IExpr) ([]byte, bool) {
	if n, ok := e.(*js.LiteralExpr); ok {
		e = *n
	}
	n, ok := e.(js.LiteralExpr)
	return n.Data, ok
}

// envPropertyName returns a key's name; the parser makes a string key a name.
func envPropertyName(name js.PropertyName) string {
	if name.Computed != nil {
		return ""
	}
	return string(name.Literal.Data)
}

// of returns what e holds: the global object (global, globalThis, window,
// self, webpack's __webpack_require__.g), process (process, a require or an
// import of "process" and its .default, through await and the interop
// wrappers), their .process and .env, or a variable's, a private one too.
//
// It keeps what each member, await or wrapper holds, and looks past a member
// only by a name that may lead to process, so a chain costs its length once.
func (a *envAST) of(e js.IExpr) envOf {
	shellScanned.Add(1)
	switch n := envUnwrap(e).(type) {
	case *js.UnaryExpr:
		if n.Op == js.AwaitToken {
			return a.memo(n, n.X, "")
		}
	case *js.Var:
		if isEnvProcessObject(string(n.Data), nil) {
			return envOf{k: envKindProcess}
		} else if slices.Contains([]string{"global", "globalThis", "window", "self"}, string(n.Data)) {
			return envOf{k: envKindGlobal}
		}
		return envOf{v: envRoot(n)}
	case *js.LiteralExpr:
		if n.TokenType == js.ThisToken { // const {vars} = this
			return envOf{v: a.holder(n)}
		}
	case *js.DotExpr:
		y, _ := envName(n.Y)
		if c, ok := envUnwrap(n.X).(*js.CallExpr); ok && string(y) == "value" && envDescriptors[envPath(c.X)] { // getOwnPropertyDescriptor(process, "env").value
			if key, ok := envLiteralString(envArg(c, 1)); ok {
				return a.memo(n, envArg(c, 0), key)
			}
		}
		if x, ok := n.X.(*js.Var); ok && string(x.Data) == "__webpack_require__" && string(y) == "g" {
			return envOf{k: envKindGlobal}
		} else if p, ok := n.Y.(*js.Var); ok { // this.#p
			return envOf{v: envRoot(p)}
		} else if envStepName(string(y)) {
			return a.memo(n, n.X, string(y))
		} else if h := a.holder(n.X); h != nil { // opts.vars
			return a.held(envProp{h, string(y)})
		}
	case *js.IndexExpr:
		y, _ := envLiteralString(n.Y)
		if k, ok := n.Y.(*js.Var); ok { // globalThis[name], name a constant
			y, _ = a.constant(k)
		}
		if envStepName(y) {
			return a.memo(n, n.X, y)
		}
	case *js.CallExpr:
		y, _ := envLiteralString(envArg(n, 0))
		if envCallee(n) == "require" && strings.TrimPrefix(y, "node:") == "process" {
			return envOf{k: envKindProcess}
		} else if (envInterop[envCallee(n)] || envCopies[envPath(n.X)]) && len(n.Args.List) > 0 {
			return a.memo(n, n.Args.List[0].Value, "")
		} else if x := envCopied(n); x != nil { // JSON.parse(JSON.stringify(process.env))
			return a.memo(n, x, "")
		} else if key, ok := envLiteralString(envArg(n, 1)); ok && envPath(n.X) == "Reflect.get" { // Reflect.get(process, "env")
			return a.memo(n, envArg(n, 0), key)
		} else if x := envMapValue(n); x != nil { // new Map([["e", process.env]]).get("e")
			return a.memo(n, x, "")
		} else if fn := envCallFn(n.X); fn != (envFn{}) { // getEnv()
			return a.held(a.returned(fn))
		}
	}
	return envOf{}
}

// envDescriptors are the calls whose value's .value is a property of their
// first argument.
var envDescriptors = map[string]bool{"Object.getOwnPropertyDescriptor": true, "Reflect.getOwnPropertyDescriptor": true}

// envMapValue returns the value that the get of a new Map of literal pairs
// may return: one that holds process.env if any does, as the scan does not
// match the keys.
func envMapValue(n *js.CallExpr) js.IExpr {
	d, ok := envUnwrap(n.X).(*js.DotExpr)
	if !ok {
		return nil
	} else if y, _ := envName(d.Y); string(y) != "get" {
		return nil
	}
	m, ok := envUnwrap(d.X).(*js.NewExpr)
	if !ok || envPath(m.X) != "Map" || m.Args == nil || len(m.Args.List) == 0 {
		return nil
	}
	pairs, _ := envUnwrap(m.Args.List[0].Value).(*js.ArrayExpr)
	for i := 0; pairs != nil && i < len(pairs.List); i++ {
		if pair, ok := envUnwrap(pairs.List[i].Value).(*js.ArrayExpr); ok && len(pair.List) == 2 && (len(pairs.List) == 1 || envProcessEnvLike(pair.List[1].Value)) {
			return pair.List[1].Value
		}
	}
	return nil
}

// envProcessEnvLike reports whether e names process.env, or the env of
// another process name, by its path.
func envProcessEnvLike(e js.IExpr) bool {
	path := envPath(e)
	return strings.HasSuffix(path, ".env") && isEnvProcessName(strings.TrimSuffix(path[strings.LastIndexByte(strings.TrimSuffix(path, ".env"), '.')+1:], ".env"))
}

// envCopies are the calls whose value is a copy of their first argument.
var envCopies = map[string]bool{"Object.freeze": true, "Object.seal": true, "structuredClone": true}

// envCopied returns the object that a copy through text or entries copies:
// JSON.parse(JSON.stringify(x)) and Object.fromEntries(Object.entries(x)),
// its entries filtered, mapped or sorted.
func envCopied(n *js.CallExpr) js.IExpr {
	switch x := envUnwrap(envArg(n, 0)); envPath(n.X) {
	case "JSON.parse":
		if c, ok := x.(*js.CallExpr); ok && envPath(c.X) == "JSON.stringify" {
			return envArg(c, 0)
		}
	case "Object.fromEntries":
		for c, ok := x.(*js.CallExpr); ok; c, ok = x.(*js.CallExpr) {
			if envPath(c.X) == "Object.entries" {
				return envArg(c, 0)
			}
			d, ok := c.X.(*js.DotExpr)
			if !ok {
				return nil
			}
			if y, _ := envName(d.Y); !envEntryMethods[string(y)] {
				return nil
			}
			x = d.X
		}
	}
	return nil
}

var envEntryMethods = map[string]bool{"filter": true, "map": true, "sort": true, "slice": true, "concat": true, "reverse": true}

// holder returns the variable a property of x belongs to: global for the
// global object, the object literal for this in its method, else named.
func (a *envAST) holder(x js.IExpr) *js.Var {
	switch n := envUnwrap(x).(type) {
	case *js.Var:
		if root := envRoot(n); root.Decl == js.NoDecl && a.of(n).k == envKindGlobal { // not var self = this
			return a.global
		} else if this, ok := a.thises[root]; ok { // const that = this
			return this
		}
		return envRoot(n)
	case *js.LiteralExpr:
		if n.TokenType == js.ThisToken {
			return cmp.Or(a.self, a.named)
		}
	}
	return nil
}

// lookup returns the variable that holds what key holds, or one of its name
// stores returns the keys a store to property y of x goes to: its holder's
// and, for this in an object literal's method, named's too, since the method
// may run on another object (Object.create, a mixin, setup.call(this)).
func (a *envAST) stores(x js.IExpr, y string) []envProp {
	if h := a.holder(x); h == nil {
		return nil
	} else if h == a.self {
		return []envProp{{h, y}, {a.named, y}}
	} else {
		return []envProp{{h, y}}
	}
}

// alone, if pass one met it.
func (a *envAST) lookup(key envProp) *js.Var {
	if v := a.props[key]; v != nil {
		return v
	}
	return a.props[envProp{a.named, key.name}]
}

// held returns what the property key holds, or the key itself for later.
func (a *envAST) held(key envProp) envOf {
	if v := a.lookup(key); v != nil {
		return envOf{v: v}
	}
	return envOf{v: key.v, p: key.name}
}

// prop returns the variable that holds what key holds, made in pass one.
func (a *envAST) prop(key envProp) *js.Var {
	v := a.props[key]
	if v == nil {
		v = &js.Var{}
		a.props[key] = v
	}
	return v
}

// keep gives the property (or return) key what o holds, in pass one.
func (a *envAST) keep(o envOf, key envProp) {
	if (o.k > 0 || o.v != nil) && !a.second {
		a.seed(o, a.prop(key))
	}
}

// into gives the property (or return) key what e gives it, in pass one, as
// walk gives a variable: through a group, the last of a comma list, either
// branch of ?:, || or ??, the right of && or of an assignment, a spread, a
// copy and Object.assign. It passes no function's body.
func (a *envAST) into(e js.IExpr, key envProp) {
	if e == nil || a.second {
		return
	}
	a.keep(a.of(e), key)
	switch n := envUnwrap(e).(type) {
	case *js.CondExpr:
		a.into(n.X, key)
		a.into(n.Y, key)
	case *js.BinaryExpr:
		op := slices.Index(envAssignOps, n.Op)
		if x, ok := n.X.(*js.Var); ok && op >= 0 && op < 4 { // o.p = v = process.env: v's value, walked with v
			a.keep(envOf{v: envRoot(x)}, key)
		} else if x, ok := n.X.(*js.DotExpr); ok && op >= 0 && op < 4 { // o.p = o.q = process.env: o.q's
			if y, ok := envName(x.Y); ok && a.holder(x.X) != nil {
				a.keep(envOf{v: a.prop(a.stores(x.X, string(y))[0])}, key)
			} else { // this.#p = or o.a.b = process.env
				a.into(n.Y, key)
			}
		} else if n.Op == js.OrToken || n.Op == js.NullishToken {
			a.into(n.X, key)
			a.into(n.Y, key)
		} else if op >= 0 && op < 4 || n.Op == js.AndToken {
			a.into(n.Y, key)
		}
	case *js.ObjectExpr:
		for _, property := range n.List {
			if property.Spread { // {...process.env}
				a.into(property.Value, key)
			}
		}
	case *js.CallExpr:
		if envPath(n.X) == "Object.assign" {
			for _, arg := range n.Args.List {
				a.into(arg.Value, key)
			}
		} else if envCopies[envPath(n.X)] {
			a.into(envArg(n, 0), key)
		}
	}
}

// returned is the key of what fn returns.
func (a *envAST) returned(fn envFn) envProp {
	if fn.v != nil {
		return envProp{fn.v, "()"}
	}
	return envProp{a.named, fn.name + "()"}
}

// envCallFn returns the function a callee names: a variable, or a property name.
func envCallFn(x js.IExpr) envFn {
	switch x := envUnwrap(x).(type) {
	case *js.Var:
		return envFn{v: envRoot(x)}
	case *js.DotExpr:
		if y, ok := envName(x.Y); ok {
			return envFn{name: string(y)}
		} else if p, ok := x.Y.(*js.Var); ok { // this.#p()
			return envFn{v: envRoot(p)}
		}
	}
	return envFn{}
}

// isEnv reports whether v (if any) holds process.env.
func (a *envAST) isEnv(v *js.Var) bool {
	return v != nil && a.kinds[v]&(1<<envKindEnv) != 0
}

// memo returns what the member y of x holds (x itself with no y), as e, once.
func (a *envAST) memo(e, x js.IExpr, y string) envOf {
	o, ok := a.ofs[e]
	if !ok {
		if o = a.of(x); y != "" {
			o = step(o, y)
		}
		a.ofs[e] = o
	}
	return o
}

// envStepName reports whether a member y may lead to process or its env.
func envStepName(y string) bool { return y == "default" || y == "env" || isEnvProcessName(y) }

// envInterop are the wrappers a bundler puts around a required module.
var envInterop = map[string]bool{"toESM": true, "importStar": true, "importDefault": true, "interopRequireDefault": true, "interopRequireWildcard": true}

// envRequires are the module loaders bundlers name, with their marks off.
var envRequires = map[string]bool{"require": true, "webpack_require": true, "nccwpck_require": true}

// envCallee returns the name of the function a call calls, with the marks of
// a bundler's shim taken off: "require" for require, __require,
// __webpack_require__ or require$1, and for import(...).
func envCallee(n *js.CallExpr) string {
	if x, ok := n.X.(*js.LiteralExpr); ok && x.TokenType == js.ImportToken {
		return "require"
	} else if x, ok := n.X.(*js.Var); ok {
		name := strings.Trim(string(x.Data), "_$0123456789")
		if envRequires[name] {
			return "require"
		}
		return name
	}
	return ""
}

// step returns what the member y of what o holds holds.
func step(o envOf, y string) envOf {
	from := envKindGlobal
	if y == "default" { // a module's default, as __toESM(require("process")).default
		if o.k == envKindProcess && o.v == nil || o.v != nil && o.steps == 0 && o.p == "" {
			return o
		}
		return envOf{}
	} else if o.p != "" {
		return envOf{}
	} else if y == "env" {
		from = envKindProcess
	} else if !isEnvProcessName(y) {
		if o.v != nil && o.steps == 0 { // a property: {vars} = opts
			return envOf{v: o.v, p: y}
		}
		return envOf{}
	}
	if o.k == from || o.v != nil && o.steps == 0 {
		return envOf{k: from + 1, steps: o.steps + 1, v: o.v}
	}
	return envOf{}
}

// seed records that to gets what o holds: a variable itself, as a module's
// default, flows to it.
func (a *envAST) seed(o envOf, to *js.Var) {
	if to != nil && o.p != "" && !a.second {
		a.propReads = append(a.propReads, envPropRead{envProp{o.v, o.p}, envRoot(to)})
	} else if to != nil && o.k == 0 && o.v != nil && !a.second {
		a.flows[o.v] = append(a.flows[o.v], envRoot(to))
	} else if to != nil && o.k > 0 && !a.second {
		if o.v == nil {
			a.kinds[envRoot(to)] |= 1 << o.k
		} else {
			a.steps[o.v] = append(a.steps[o.v], envStep{o.k - o.steps, o.k, envRoot(to)})
		}
	}
}

// is reports whether o holds kind k.
func (a *envAST) is(o envOf, k int) bool {
	if o.p != "" {
		v := a.lookup(envProp{o.v, o.p})
		return v != nil && a.kinds[v]&(1<<k) != 0
	}
	if o.v != nil && o.steps == 0 {
		return a.kinds[o.v]&(1<<k) != 0
	}
	return o.k == k && (o.v == nil || a.kinds[o.v]&(1<<(k-o.steps)) != 0)
}

func envArg(call *js.CallExpr, n int) js.IExpr {
	if n < len(call.Args.List) && !call.Args.List[n].Rest {
		return call.Args.List[n].Value
	}
	return nil
}

func (a *envAST) offset(b []byte) int {
	if at := int(reflect.ValueOf(b).Pointer() - a.base); len(b) > 0 && at >= 0 && at+len(b) <= len(a.buf) {
		return at
	}
	return -1
}

// anchor passes a literal: it places each use since the one before.
func (a *envAST) anchor(b []byte) {
	if at := a.offset(b); a.second && at >= 0 {
		a.bad = a.bad || at < a.prev
		a.place(at)
		a.prev = max(a.prev, at+len(b))
	}
}

// place gives each pending use the place of an identifier of its name between
// prev and end, in order, when the counts agree.
func (a *envAST) place(end int) {
	if len(a.pending) == 0 {
		return
	}
	found := map[string][]int{}
	for i := a.prev; i < end; {
		c := a.buf[i]
		switch {
		case c == '/' && i+1 < end && a.buf[i+1] == '/':
			for i < end && a.buf[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < end && a.buf[i+1] == '*':
			i += 2
			for i < end && !(a.buf[i-1] == '*' && a.buf[i] == '/') {
				i++
			}
			i++
		case isEnvIdentByte(c) || c == '\\' || c >= 0x80 || c == '#': // #name is private
			start := i
			for i++; i < end && (isEnvIdentByte(a.buf[i]) || a.buf[i] == '\\' || a.buf[i] >= 0x80); i++ {
			}
			name := string(a.buf[start:i])
			if a.want[name] { // a name after a dot is a literal, passed already
				found[name] = append(found[name], start)
			}
		default:
			i++
		}
	}
	for name, refs := range a.pending {
		if len(found[name]) == len(refs) {
			for i, r := range refs {
				a.refs[r].at = found[name][i]
			}
		}
	}
	clear(a.pending)
}

// read notes in pass two a read of process.env through the property name at
// at, or through a call when call is set.
func (a *envAST) read(name string, at int, call, alone bool, closes int) {
	if at >= 0 {
		a.reads = append(a.reads, len(a.refs))
		a.refs = append(a.refs, envRef{name: name, at: at, gap: a.prev, member: true, call: call, alone: alone, close: closes})
	}
}

// closed returns the groups that close after n, the read of a property.
func (a *envAST) closed(n js.IExpr) int {
	if n == a.close {
		return a.closes
	}
	return 0
}

func (a *envAST) ref(v *js.Var, role int) {
	root, name := envRoot(v), string(v.Data)
	if !a.second && role == envRoleBind {
		a.writes[root]++
	}
	if !a.second || !a.want[name] {
		return
	}
	if a.pending[name] = append(a.pending[name], len(a.refs)); role == envRoleRead && a.kinds[root]&(1<<envKindEnv) != 0 {
		a.reads = append(a.reads, len(a.refs))
	}
	a.refs = append(a.refs, envRef{name: name, at: -1, gap: a.prev})
}

func (a *envAST) stmts(list []js.IStmt) {
	for _, s := range list {
		a.stmt(s)
	}
}

func (a *envAST) stmt(s js.IStmt) {
	switch n := s.(type) {
	case *js.BlockStmt:
		if n != nil {
			a.stmts(n.List)
		}
	case *js.ExprStmt:
		a.seq(n.Value)
	case *js.VarDecl, *js.FuncDecl, *js.ClassDecl:
		a.value(s.(js.IExpr), nil, envFn{})
	case *js.IfStmt:
		a.seq(n.Cond, n.Body, n.Else)
	case *js.DoWhileStmt:
		a.seq(n.Body, n.Cond)
	case *js.WhileStmt:
		a.seq(n.Cond, n.Body)
	case *js.ForStmt:
		a.seq(n.Init, n.Cond, n.Post, n.Body)
	case *js.ForInStmt:
		a.expr(n.Init, envRoleBind)
		a.seq(n.Value, n.Body)
	case *js.ForOfStmt:
		if list, ok := envUnwrap(n.Value).(*js.ArrayExpr); ok { // for (const [e] of [[process.env]])
			for _, element := range list.List {
				if decl, ok := n.Init.(*js.VarDecl); ok && len(decl.List) == 1 && !element.Spread {
					a.destructure(element.Value, a.of(element.Value), decl.List[0].Binding)
				} else if !element.Spread {
					a.target(element.Value, a.of(element.Value), n.Init)
				}
			}
		}
		a.expr(n.Init, envRoleBind)
		a.seq(n.Value, n.Body)
	case *js.SwitchStmt:
		a.seq(n.Init)
		for _, c := range n.List {
			a.seq(c.Cond)
			a.stmts(c.List)
		}
	case *js.ReturnStmt:
		if a.fn != (envFn{}) { // function getEnv() { return process.env }
			a.into(n.Value, a.returned(a.fn))
		}
		a.seq(n.Value)
	case *js.ThrowStmt:
		a.seq(n.Value)
	case *js.WithStmt:
		a.seq(n.Cond, n.Body)
	case *js.LabelledStmt:
		a.seq(n.Value)
	case *js.TryStmt:
		a.seq(n.Body)
		a.binding(n.Binding)
		a.seq(n.Catch, n.Finally)
	case *js.ImportStmt:
		process := strings.TrimPrefix(strings.Trim(string(n.Module), `"'`), "node:") == "process"
		if a.imported[string(n.Default)] = true; process && !a.second {
			a.imports[string(n.Default)] |= 1 << envKindProcess
		}
		for _, alias := range n.List {
			if a.imported[string(alias.Name)], a.imported[string(alias.Binding)] = true, true; process && !a.second {
				// import * as p, {default as p} and {env as e}
				k := map[string]int{"*": envKindProcess, "default": envKindProcess, "env": envKindEnv}[cmp.Or(string(alias.Name), string(alias.Binding))]
				a.imports[string(alias.Binding)] |= 1 << k
			}
		}
		a.anchor(n.Module) // past the names it binds
	case *js.ExportStmt:
		a.value(n.Decl, nil, envFn{})
	}
}

// seq passes nodes in order: a statement, or an expression that is read.
func (a *envAST) seq(nodes ...js.INode) {
	for _, node := range nodes {
		if s, ok := node.(js.IStmt); ok {
			a.stmt(s)
		} else if e, ok := node.(js.IExpr); ok {
			a.expr(e, envRoleRead)
		}
	}
}

// element passes a binding and its default, which the binding may get.
func (a *envAST) element(element js.BindingElement, decl bool) {
	a.binding(element.Binding)
	v, ok := element.Binding.(*js.Var)
	if !ok { // const {env: e} = process, [e] = [process.env]
		a.destructure(element.Default, a.of(element.Default), element.Binding)
		a.expr(element.Default, envRoleRead)
		return
	}
	if value, ok := envLiteralString(element.Default); decl && ok && !a.second {
		a.values[envRoot(v)] = value
	} else if list, ok := element.Default.(*js.ArrayExpr); decl && ok && !a.second {
		var texts []string
		for _, item := range list.List {
			if text, ok := envLiteralString(item.Value); ok && !item.Spread {
				texts = append(texts, text)
			}
		}
		if len(texts) == len(list.List) {
			a.arrays[envRoot(v)] = texts
		}
	}
	if this, ok := element.Default.(*js.LiteralExpr); ok && this.TokenType == js.ThisToken && !a.second {
		a.thises[envRoot(v)] = a.holder(this) // const that = this
	}
	a.value(element.Default, v, envFn{v: envRoot(v)})
}

// copied gives a pattern that takes keys of a copy of an object, such as
// const {A} = {...process.env}, Object.freeze(process.env) or
// opts.env || process.env (or through ?:, await or an assignment), what the
// copy holds, and in pass two notes its literal keys as names when that is
// process.env: no receiver's text shows them.
func (a *envAST) copied(e js.IExpr, keys []*js.PropertyName) (envOf, bool) {
	switch n := envUnwrap(e).(type) {
	case *js.ObjectExpr, *js.CondExpr, *js.BinaryExpr: // {...process.env}, x ? y : process.env, x || process.env
	case *js.UnaryExpr:
		if n.Op != js.AwaitToken {
			return envOf{}, false
		}
	case *js.CallExpr:
		if !envCopies[envPath(n.X)] && envPath(n.X) != "Object.assign" && envCopied(n) == nil {
			return envOf{}, false
		}
	default:
		return envOf{}, false
	}
	v := a.copies[e]
	if v == nil {
		v = &js.Var{}
		a.copies[e] = v
	}
	a.into(e, envProp{v, ""})
	held := a.prop(envProp{v, ""})
	if a.second && a.isEnv(held) {
		for _, key := range keys {
			if key != nil {
				a.names = append(a.names, envRef{name: envKeyName(*key), gap: a.prev})
			}
		}
	}
	return envOf{v: held}, true
}

// destructure gives each name of pattern b what its part of e, holding o,
// holds: an array pattern takes the elements of an array literal before a
// spread.
func (a *envAST) destructure(e js.IExpr, o envOf, b js.IBinding) {
	switch n := b.(type) {
	case *js.Var:
		a.seed(o, n)
	case *js.BindingObject:
		keys := make([]*js.PropertyName, len(n.List))
		for i, item := range n.List {
			keys[i] = item.Key
		}
		if c, ok := a.copied(e, keys); ok { // const {A, ...rest} = {...process.env}
			o = c
		}
		for _, item := range n.List {
			if item.Key == nil {
				continue
			}
			name := envKeyName(*item.Key)
			if inner, ok := item.Value.Binding.(*js.BindingObject); ok && envStepName(name) && a.is(step(o, name), envKindEnv) { // const {env: {A}} = process
				for _, in := range inner.List { // a key is never nil in a pattern
					a.names = append(a.names, envRef{name: envKeyName(*in.Key), gap: a.prev})
				}
			}
			a.destructure(envPart(e, name), step(o, name), item.Value.Binding)
		}
		if n.Rest != nil { // const {A, ...rest} = process.env: a copy
			a.seed(o, n.Rest)
		}
	case *js.BindingArray:
		if list, ok := envUnwrap(e).(*js.ArrayExpr); ok {
			for i, item := range n.List[:min(len(n.List), len(list.List))] {
				if list.List[i].Spread {
					break
				}
				a.destructure(list.List[i].Value, a.of(list.List[i].Value), item.Binding)
			}
		}
	}
}

// envPart returns the value of key in e when e is an object literal, the
// last one given, as in {a: {...process.env}}.
func envPart(e js.IExpr, key string) (part js.IExpr) {
	if n, ok := envUnwrap(e).(*js.ObjectExpr); ok {
		for _, property := range n.List {
			if property.Name != nil && envKeyName(*property.Name) == key {
				part = property.Value
			}
		}
	}
	return part
}

// target gives an assignment target x what e, holding o, gives it, as
// destructure does a pattern; o.e is a property.
func (a *envAST) target(e js.IExpr, o envOf, x js.IExpr) {
	if b, ok := x.(*js.BinaryExpr); ok && b.Op == js.EqToken { // {env: e = {}}
		x = b.X
	}
	switch t := x.(type) {
	case *js.Var:
		a.seed(o, t)
	case *js.DotExpr: // ({env: o.e} = process)
		if y, ok := envName(t.Y); ok {
			for _, key := range a.stores(t.X, string(y)) {
				a.keep(o, key)
			}
		}
	case *js.ObjectExpr:
		keys := make([]*js.PropertyName, len(t.List))
		for i, property := range t.List {
			keys[i] = property.Name
		}
		if c, ok := a.copied(e, keys); ok { // ({A, ...rest} = {...process.env})
			o = c
		}
		for _, property := range t.List {
			if property.Name != nil {
				a.target(nil, step(o, envKeyName(*property.Name)), property.Value)
			} else { // ({A, ...rest} = process.env): a copy
				a.target(nil, o, property.Value)
			}
		}
	case *js.ArrayExpr:
		if list, ok := envUnwrap(e).(*js.ArrayExpr); ok {
			for i, element := range t.List[:min(len(t.List), len(list.List))] {
				if element.Spread || list.List[i].Spread {
					break
				}
				a.target(list.List[i].Value, a.of(list.List[i].Value), element.Value)
			}
		}
	}
}

// envKeyName returns a key's name, a computed string key's too.
func envKeyName(name js.PropertyName) string {
	key, _ := envLiteralString(name.Computed)
	return cmp.Or(envPropertyName(name), key)
}

func (a *envAST) binding(b js.IBinding) {
	switch n := b.(type) {
	case *js.Var:
		a.ref(n, envRoleBind)
	case *js.BindingArray:
		for _, element := range n.List {
			a.element(element, false)
		}
		a.binding(n.Rest)
	case *js.BindingObject:
		for _, item := range n.List {
			if item.Key != nil {
				a.propertyName(*item.Key)
			}
			a.element(item.Value, false)
		}
		if n.Rest != nil {
			a.ref(n.Rest, envRoleBind)
		}
	}
}

func (a *envAST) propertyName(name js.PropertyName) {
	if name.Computed != nil {
		a.expr(name.Computed, envRoleRead)
	} else {
		a.anchor(name.Literal.Data)
	}
}

// function passes a function; a set fn makes its plain parameters a helper's.
func (a *envAST) function(fn envFn, params js.Params, body js.BlockStmt) {
	outer := a.fn
	defer func() { a.fn = outer }()
	a.fn = fn
	for i, element := range params.List {
		if v, ok := element.Binding.(*js.Var); ok && fn != (envFn{}) && !a.second {
			a.params[envRoot(v)] = envParam{fn, i}
		}
		a.element(element, false)
	}
	a.binding(params.Rest)
	a.stmts(body.List)
}

func (a *envAST) method(n *js.MethodDecl) {
	fn := a.member(n.Name)
	a.function(fn, n.Params, n.Body)
	if n.Get { // get vars() { return process.env }: o.vars
		a.seed(envOf{v: a.prop(a.returned(fn))}, cmp.Or(fn.v, a.prop(envProp{a.named, fn.name})))
	}
}

// member passes the name of a class member or a method, and returns it as a
// function: a private name is a variable of its class.
func (a *envAST) member(name js.ClassElementName) envFn {
	if name.Private != nil {
		a.ref(name.Private, envRoleBind)
		return envFn{v: envRoot(name.Private)}
	}
	a.propertyName(name.PropertyName)
	return envFn{name: envPropertyName(name.PropertyName)}
}

func (a *envAST) expr(e js.IExpr, role int) { a.walk(e, nil, envFn{}, role) }

// value passes e, whose value to (if any) or the function fn may get: through
// a group, the last of a comma list, either branch of ?:, || or ??, the right
// of &&, and __name(fn, "name").
func (a *envAST) value(e js.IExpr, to *js.Var, fn envFn) { a.walk(e, to, fn, envRoleRead) }

func (a *envAST) walk(e js.IExpr, to *js.Var, fn envFn, role int) {
	a.seed(a.of(e), to)
	switch n := e.(type) {
	case *js.Var:
		if to != nil {
			if a.of(n).v == nil && !a.second { // seed made any other n flow to to
				a.flows[envRoot(n)] = append(a.flows[envRoot(n)], envRoot(to))
			}
			role = envRoleFlow
		}
		a.ref(n, role)
	case *js.LiteralExpr, js.LiteralExpr:
		b, _ := envName(e)
		a.anchor(b)
	case *js.GroupExpr:
		a.walk(n.X, to, fn, role)
	case *js.CommaExpr:
		for _, x := range n.List[:len(n.List)-1] {
			a.expr(x, envRoleRead)
		}
		a.value(n.List[len(n.List)-1], to, fn)
	case *js.CondExpr:
		a.expr(n.Cond, envRoleRead)
		a.value(n.X, to, fn)
		a.value(n.Y, to, fn)
	case *js.BinaryExpr:
		if to == nil || n.Op != js.OrToken && n.Op != js.NullishToken && n.Op != js.AndToken {
			a.binary(n)
			return
		} else if n.Op == js.AndToken {
			a.expr(n.X, envRoleRead) // what is false is no object
		} else {
			a.value(n.X, to, fn)
		}
		a.value(n.Y, to, fn)
	case *js.FuncDecl:
		if n.Name != nil {
			a.ref(n.Name, envRoleBind)
			if fn == (envFn{}) { // callers of an expression use its binding
				fn = envFn{v: envRoot(n.Name)}
			}
		}
		a.function(fn, n.Params, n.Body)
	case *js.ArrowFunc:
		a.function(fn, n.Params, n.Body)
	case *js.ClassDecl:
		if n.Name != nil {
			a.ref(n.Name, envRoleBind)
		}
		a.expr(n.Extends, envRoleRead)
		self := a.self
		defer func() { a.self = self }()
		a.self = nil
		for _, element := range n.List {
			switch {
			case element.StaticBlock != nil:
				a.stmt(element.StaticBlock)
			case element.Method != nil:
				a.method(element.Method)
			default:
				fn := a.member(element.Name)
				a.into(element.Init, envProp{a.named, fn.name}) // this.vars, C.vars
				a.value(element.Init, fn.v, fn)
			}
		}
	case *js.VarDecl:
		for _, element := range n.List {
			a.element(element, true)
		}
	case *js.ArrayExpr:
		for _, element := range n.List {
			a.expr(element.Value, role)
		}
	case *js.ObjectExpr:
		for _, property := range n.List {
			name := ""
			if property.Name != nil {
				a.propertyName(*property.Name)
				name = envPropertyName(*property.Name)
			}
			if method, ok := property.Value.(*js.MethodDecl); ok {
				self := a.self
				if to != nil { // this in the method is the literal
					a.self = envRoot(to)
				}
				a.method(method)
				a.self = self
			} else if role == envRoleBind {
				a.expr(property.Value, role)
			} else if property.Spread { // {...process.env} is a copy
				a.value(property.Value, to, envFn{})
			} else {
				if to != nil { // {vars: process.env}
					a.into(property.Value, envProp{envRoot(to), name})
				}
				a.value(property.Value, nil, envFn{name: name})
			}
			a.expr(property.Init, envRoleRead)
		}
	case *js.TemplateExpr:
		a.expr(n.Tag, envRoleRead)
		for _, part := range n.List {
			a.anchor(part.Value)
			a.expr(part.Expr, envRoleRead)
		}
		a.anchor(n.Tail)
	case *js.DotExpr:
		closes, x, groups := a.closed(n), n.X, 0
		for g, ok := x.(*js.GroupExpr); ok; g, ok = x.(*js.GroupExpr) {
			x, groups = g.X, groups+1
		}
		if groups > 0 { // (getEnv()).X, (o.vars).X
			a.close, a.closes = x, groups
		}
		if y, ok := envName(n.Y); ok && a.hidden(n.X) {
			a.keyRead(n.X, string(y))
		}
		a.expr(n.X, envRoleRead)
		if y, ok := envName(n.Y); ok && to == nil && a.second && role != envRoleBind && !envStepName(string(y)) {
			if h := a.holder(n.X); h != nil && a.isEnv(a.lookup(envProp{h, string(y)})) { // opts.vars, not to a variable
				a.read(string(y), a.offset(y), false, a.props[envProp{h, string(y)}] == nil, closes)
			}
		}
		a.expr(n.Y, envRoleRead)
	case *js.IndexExpr:
		if key, ok := a.indexKey(n.Y); ok { // process.env[k[0]]
			a.keyRead(n.X, key)
		}
		a.expr(n.X, envRoleRead)
		key, ok := n.Y.(*js.Var)
		if !ok {
			a.expr(n.Y, envRoleRead)
			return
		}
		o := a.key(n.X, key)
		refs := len(a.refs)
		if a.ref(key, envRoleRead); len(a.refs) > refs && a.is(o, envKindEnv) {
			if value, ok := a.constant(key); ok {
				a.keys, a.strs = append(a.keys, [2]int{refs, len(a.strs)}), append(a.strs, value)
			}
		}
	case *js.NewExpr:
		a.expr(n.X, envRoleRead)
		if n.Args != nil {
			a.args(n.Args.List)
		}
	case *js.CallExpr:
		// esbuild's keepNames wraps a function as __name(fn, "name").
		if x, ok := n.X.(*js.Var); ok && strings.TrimRight(string(x.Data), "0123456789") == "__name" && len(n.Args.List) == 2 {
			a.ref(x, envRoleRead)
			a.walk(n.Args.List[0].Value, to, fn, role)
			a.expr(n.Args.List[1].Value, envRoleRead)
			return
		} else if (envInterop[envCallee(n)] || envCopies[envPath(n.X)]) && len(n.Args.List) > 0 { // __toESM(m)
			a.expr(n.X, envRoleRead)
			a.walk(n.Args.List[0].Value, to, fn, role)
			a.args(n.Args.List[1:])
			return
		} else if envPath(n.X) == "Object.assign" && len(n.Args.List) > 0 { // a copy into its first argument
			a.expr(n.X, envRoleRead)
			t, into := n.Args.List[0].Value.(*js.Var)
			if into = into && to == nil; into {
				to = t // the copy is t itself
			}
			var keys []envProp
			if d, ok := n.Args.List[0].Value.(*js.DotExpr); ok { // Object.assign(o.vars, process.env)
				if y, ok := envName(d.Y); ok {
					keys = a.stores(d.X, string(y))
				}
			}
			this, _ := n.Args.List[0].Value.(*js.LiteralExpr)
			for _, arg := range n.Args.List {
				if t != nil && arg.Value != t {
					a.seed(a.of(arg.Value), t)
				}
				for _, key := range keys {
					a.into(arg.Value, key)
				}
				if _, ok := arg.Value.(*js.ObjectExpr); ok && to == nil && this != nil && this.TokenType == js.ThisToken {
					a.walk(arg.Value, a.holder(this), envFn{}, role) // Object.assign(this, {vars: process.env})
				} else {
					a.walk(arg.Value, to, envFn{}, role)
				}
			}
			return
		}
		a.call(n, to)
	case *js.UnaryExpr:
		if n.Op == js.PreIncrToken || n.Op == js.PreDecrToken || n.Op == js.PostIncrToken || n.Op == js.PostDecrToken {
			role = envRoleBind
		}
		a.expr(n.X, role)
	case *js.YieldExpr:
		a.expr(n.X, envRoleRead)
	}
}

func (a *envAST) args(list []js.Arg) {
	for _, arg := range list {
		a.expr(arg.Value, envRoleRead)
	}
}

func (a *envAST) binary(n *js.BinaryExpr) {
	op := slices.Index(envAssignOps, n.Op)
	if op < 0 {
		if n.Op == js.InToken {
			a.key(n.Y, n.X)
		}
		a.expr(n.X, envRoleRead)
		a.expr(n.Y, envRoleRead)
		return
	}
	switch x := n.X.(type) {
	case *js.Var:
		a.ref(x, envRoleBind)
		if this, ok := n.Y.(*js.LiteralExpr); ok && this.TokenType == js.ThisToken && op == 0 && !a.second {
			a.thises[envRoot(x)] = a.holder(this) // that = this
		}
		if op < 4 {
			a.value(n.Y, x, envFn{v: envRoot(x)})
			return
		}
	case *js.DotExpr:
		if p, ok := x.Y.(*js.Var); ok && op < 4 { // this.#p, a private name
			a.expr(x.X, envRoleRead)
			a.ref(p, envRoleBind)
			a.value(n.Y, p, envFn{v: envRoot(p)})
			return
		}
		if y, ok := envName(x.Y); ok && op < 4 { // opts.vars = process.env
			for _, key := range a.stores(x.X, string(y)) {
				a.into(n.Y, key)
			}
		}
		a.expr(x, envRoleBind)
		if y, ok := envName(x.Y); ok && op == 0 {
			a.value(n.Y, nil, envFn{name: string(y)})
			return
		}
	case *js.ObjectExpr, *js.ArrayExpr:
		a.target(n.Y, a.of(n.Y), x) // ({env} = process)
		a.expr(x, envRoleBind)
	default:
		a.expr(x, envRoleBind)
	}
	a.expr(n.Y, envRoleRead)
}

// key notes in pass one that k may be a key of object, and returns what the
// object holds.
func (a *envAST) key(object, k js.IExpr) envOf {
	o := a.of(object)
	if key, ok := k.(*js.Var); ok && !a.second {
		a.keyed = append(a.keyed, envKeyed{o, envRoot(key)})
	}
	return o
}

// envPresence names the calls that check a key of an object, by callee.
var envPresence = map[string]bool{"Object.hasOwn": true, "Reflect.get": true, "Reflect.has": true, "Object.prototype.hasOwnProperty.call": true, "Object.getOwnPropertyDescriptor": true, "Reflect.getOwnPropertyDescriptor": true}

func envPath(e js.IExpr) string {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return string(n.Data)
	case *js.DotExpr:
		if y, ok := envName(n.Y); ok {
			return envPath(n.X) + "." + string(y)
		}
	}
	return ""
}

func (a *envAST) call(n *js.CallExpr, to *js.Var) {
	if x, ok := n.X.(*js.DotExpr); ok && envPath(x) == envPath(x.X)+".hasOwnProperty" {
		a.key(x.X, envArg(n, 0))
		if key, ok := a.indexKey(envArg(n, 0)); ok {
			a.keyRead(x.X, key) // process.env.hasOwnProperty("X")
		}
	} else if envPresence[envPath(n.X)] {
		a.key(envArg(n, 0), envArg(n, 1))
		if key, ok := a.indexKey(envArg(n, 1)); ok {
			a.keyRead(envArg(n, 0), key) // Object.hasOwn(process.env, "X")
		}
	}
	a.each(n)
	call, closes := envASTCall{ref: -1, at: -1, optional: n.Optional, args: n.Args.List}, a.closed(n)
	switch x := envUnwrap(n.X).(type) {
	case *js.Var:
		call.fn = envFn{v: envRoot(x)}
	case *js.DotExpr:
		if y, ok := envName(x.Y); ok {
			call.fn, call.at = envFn{name: string(y)}, a.offset(y)
		} else if p, ok := x.Y.(*js.Var); ok { // this.#p(...)
			call.fn = envFn{v: envRoot(p)}
		}
	}
	refs := len(a.refs)
	a.expr(n.X, envRoleRead)
	if call.fn != (envFn{}) && to == nil && a.second && a.isEnv(a.lookup(a.returned(call.fn))) { // getEnv().X
		if call.fn.v != nil && len(a.refs) > refs {
			a.reads, a.refs[len(a.refs)-1].call, a.refs[len(a.refs)-1].close = append(a.reads, len(a.refs)-1), true, closes
		} else if call.fn.v == nil {
			a.read(call.fn.name, call.at, true, a.holder(envUnwrap(n.X).(*js.DotExpr).X) != a.named, closes) // o.get() matches any get by name
		}
	}
	if call.places = a.helpers[call.fn]; len(call.places) > 0 {
		if call.fn.v != nil && len(a.refs) > refs {
			call.ref = len(a.refs) - 1
		}
		a.calls = append(a.calls, call)
	}
	a.args(n.Args.List)
}

// envObjectMethods are the members of every object, which name no variable.
var envObjectMethods = map[string]bool{"hasOwnProperty": true, "toString": true, "valueOf": true, "propertyIsEnumerable": true, "isPrototypeOf": true, "toLocaleString": true, "constructor": true, "__proto__": true}

// keyRead notes key as a name when x, the object of an index, a key test or
// a member in a form whose read no receiver's text shows (hidden), holds
// process.env. Pass two runs whenever a variable holds it, so a keyRead
// before the variable's binding is placed there.
func (a *envAST) keyRead(x js.IExpr, key string) {
	if envObjectMethods[key] {
		return
	}
	o := a.of(x)
	if c, ok := a.copied(x, nil); ok {
		o = c
	}
	if a.is(o, envKindEnv) {
		a.names = append(a.names, envRef{name: key, gap: a.prev})
	}
}

// hidden reports whether x, the object of a member, is a form whose read of
// process.env no receiver's text shows: a copy, Reflect.get, a property
// descriptor's value or a Map's get.
func (a *envAST) hidden(x js.IExpr) bool {
	switch n := envUnwrap(x).(type) {
	case *js.ObjectExpr, *js.CondExpr:
		return true
	case *js.BinaryExpr:
		return n.Op == js.OrToken || n.Op == js.NullishToken
	case *js.UnaryExpr:
		return n.Op == js.AwaitToken
	case *js.CallExpr:
		return envCopies[envPath(n.X)] || envPath(n.X) == "Object.assign" || envPath(n.X) == "Reflect.get" || envCopied(n) != nil || envMapValue(n) != nil
	case *js.DotExpr:
		y, _ := envName(n.Y)
		return string(y) == "value"
	}
	return false
}

// indexKey returns the text of a key: a string, a constant, or an element of
// a constant array of strings at a literal index, as in k[0].
func (a *envAST) indexKey(e js.IExpr) (string, bool) {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return a.constant(n)
	case *js.IndexExpr:
		v, ok := envUnwrap(n.X).(*js.Var)
		index, isIndex := envUnwrap(n.Y).(*js.LiteralExpr)
		if !ok || !isIndex || a.writes[envRoot(v)] != 1 {
			return "", false
		}
		i, err := strconv.Atoi(string(index.Data))
		if list := a.arrays[envRoot(v)]; err == nil && i < len(list) { // a literal index has no sign
			return list[i], true
		}
		return "", false
	}
	return envLiteralString(e)
}

// envArrayMethods are the array methods whose callback takes each element.
var envArrayMethods = map[string]bool{"map": true, "forEach": true, "filter": true, "find": true, "findLast": true, "some": true, "every": true, "flatMap": true}

// each gives the first parameter of a callback over an array literal, as in
// [process.env].map(e => e.X), what each element holds, in pass one.
func (a *envAST) each(n *js.CallExpr) {
	d, ok := envUnwrap(n.X).(*js.DotExpr)
	if !ok { // seed takes it in pass one alone
		return
	}
	list, ok := envUnwrap(d.X).(*js.ArrayExpr)
	if y, _ := envName(d.Y); !ok || !envArrayMethods[string(y)] {
		return
	}
	var params js.Params
	switch f := envUnwrap(envArg(n, 0)).(type) {
	case *js.ArrowFunc:
		params = f.Params
	case *js.FuncDecl:
		params = f.Params
	default:
		return
	}
	if v, ok := envFirstParam(params); ok {
		for _, item := range list.List {
			a.seed(a.of(item.Value), v)
		}
	}
}

// envFirstParam returns the variable of the first parameter, if it is one.
func envFirstParam(params js.Params) (*js.Var, bool) {
	if len(params.List) == 0 {
		return nil, false
	}
	v, ok := params.List[0].Binding.(*js.Var)
	return v, ok
}

// constant returns the string of a variable bound once, to a string.
func (a *envAST) constant(v *js.Var) (string, bool) {
	value, ok := a.values[envRoot(v)]
	return value, ok && a.writes[envRoot(v)] == 1 && !a.imported[string(v.Data)]
}

// analyze reads the tree once for the variables that hold process.env, the
// helpers and the constants, then once more for the places of their uses.
func (a *envAST) analyze(ast *js.AST) {
	a.kinds, a.flows, a.steps, a.params = map[*js.Var]int{}, map[*js.Var][]*js.Var{}, map[*js.Var][]envStep{}, map[*js.Var]envParam{}
	a.writes, a.values, a.helpers, a.imported, a.imports = map[*js.Var]int{}, map[*js.Var]string{}, map[envFn][]int{}, map[string]bool{}, map[string]int{}
	a.arrays = map[*js.Var][]string{}
	a.top, a.ofs, a.props, a.named, a.global = &ast.Scope, map[js.IExpr]envOf{}, map[envProp]*js.Var{}, &js.Var{}, &js.Var{}
	a.thises, a.copies = map[*js.Var]*js.Var{}, map[js.IExpr]*js.Var{}
	a.stmts(ast.List)
	for _, r := range a.propReads {
		if v := a.lookup(r.key); v != nil {
			a.flows[v] = append(a.flows[v], r.to)
		}
	}
	for _, v := range a.top.Undeclared { // what an import binds is undeclared here
		a.kinds[v] |= a.imports[string(v.Data)]
	}
	for work := slices.Collect(maps.Keys(a.kinds)); len(work) > 0; {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		for _, to := range a.flows[v] {
			if a.kinds[to]|a.kinds[v] != a.kinds[to] {
				a.kinds[to], work = a.kinds[to]|a.kinds[v], append(work, to)
			}
		}
		for _, s := range a.steps[v] {
			if a.kinds[v]&(1<<s.from) != 0 && a.kinds[s.to]&(1<<s.k) == 0 {
				a.kinds[s.to], work = a.kinds[s.to]|1<<s.k, append(work, s.to)
			}
		}
	}
	a.want = map[string]bool{}
	for v, k := range a.kinds {
		if k&(1<<envKindEnv) != 0 {
			a.want[string(v.Data)] = true
		}
	}
	for key, v := range a.props {
		if key.name == "()" && a.isEnv(v) {
			a.want[string(key.v.Data)] = true // the callee of getEnv()
		}
	}
	for _, k := range a.keyed {
		if a.is(k.o, envKindEnv) {
			if param, ok := a.params[k.p]; ok {
				a.helpers[param.fn] = append(a.helpers[param.fn], param.arg)
				if param.fn.v != nil {
					a.want[string(param.fn.v.Data)] = true
				}
			}
			if _, ok := a.constant(k.p); ok {
				a.want[string(k.p.Data)] = true
			}
		}
	}
	if len(a.want) == 0 && len(a.helpers) == 0 { // a property that holds process.env is in want
		return
	}
	a.second, a.prev, a.pending = true, 0, map[string][]int{}
	a.stmts(ast.List)
	a.place(len(a.buf))
}

// envUnparsed is the load refused for a file that the parser refuses or fails
// on: the check cannot see what such a file loads or runs.
const envUnparsed = "the parser refuses it or fails on it"

// envOutside follows a load that envLoadCheck refuses.
const envOutside = " loads a file outside the bundle or one that need not be JavaScript, which Node may run unscanned"

// envASTFile reads the file at at of the bundle, or reports it does not parse.
func envASTFile(text string, at int, file string) (a *envAST, ok bool) {
	a = &envAST{buf: make([]byte, len(text), len(text)+1)}
	copy(a.buf, text)
	a.base = reflect.ValueOf(a.buf[:1]).Pointer()
	defer func() {
		if recover() != nil {
			a, ok = nil, false
		}
	}()
	ast, err := js.Parse(parse.NewInputBytes(a.buf), js.Options{})
	if err != nil {
		return nil, false
	}
	a.analyze(ast)
	a.settle(at)
	check := &envLoadCheck{a: a, file: file, callees: map[js.IExpr]bool{}, aliases: map[*js.Var]byte{}, named: map[string]byte{}, browser: map[any]bool{}, modules: map[string]bool{}, written: map[js.IExpr]bool{}, environs: map[js.INode]bool{}, folded: map[js.INode]bool{}, protos: map[*js.Var]string{}, runs: map[int]string{}, imports: map[string]string{}, seen: map[string]int{}, found: map[string][]int{}}
	js.Walk(&envAliasWalk{c: check}, ast)
	check.bind()
	check.settleProtos(ast)
	check.ranModules = map[js.IExpr]string{}
	js.Walk(check, ast)
	a.load, a.sites = check.refused, check.sites
	return a, true
}

// settle moves each use to the bundle, or leaves it with no place when an
// anchor came out of order.
func (a *envAST) settle(at int) {
	for i := range a.refs {
		if a.refs[i].gap += at; a.refs[i].at >= 0 && !a.bad {
			a.refs[i].at += at
		} else {
			a.refs[i].at = -1
		}
	}
}

// envASTScan reads each file of src, before its line ends change, with envAST:
// a receiver for each use of a variable that holds process.env, each constant
// key by its offset, the lookups of the arguments of each helper call, and
// the first load that envLoadCheck refuses (with envOutside), or envUnparsed
// for a file that does not parse, each after the name of its file, and the
// offset at which each file starts.
func envASTScan(src string, files []string, add func(string, bool) bool, families, dynamic envUses) (reads []envReceiver, keys map[int]string, lookups []envLookup, load string, starts []int) {
	keys = map[int]string{}
	at := 0
	for n, text := range strings.Split(src, envFileSeparator) {
		start, name := at, strconv.Itoa(n+1)
		starts = append(starts, start)
		if at += len(text) + len(envFileSeparator); n < len(files) {
			name = files[n]
		}
		shellScanned.Add(uint64(2 * len(text)))
		a, ok := envASTFile(text, start, name)
		if !ok {
			// A file past the parser (over 1000 nested expressions, say),
			// or one that panics the walk, is unsure by its text, and the
			// check cannot read what it loads or runs: the read refuses it.
			sum := sha256.Sum256([]byte(text))
			dynamic.add("unsure parse-error "+name+" "+hex.EncodeToString(sum[:6]), start)
			if load == "" {
				load = name + ": " + envUnparsed + ", so the scan cannot see what it loads or runs"
			}
			continue
		}
		if a.load != "" && load == "" {
			load = name + ": " + a.load + envOutside
		}
		for _, site := range a.sites {
			dynamic.add(site.key, start+max(0, site.at))
		}
		for _, r := range a.reads {
			ref := a.refs[r]
			end, text := ref.at+len(ref.name), envTrailingDigits.ReplaceAllString(ref.name, "$1")
			if ref.call { // getEnv().X reads past the )
				end, text = envCallEnd(src, end), text+"()"
			}
			for k := 0; k < ref.close && end >= 0; k++ { // (getEnv()).X reads past the group's )
				end = min(envSkipForward(src, end)+1, len(src))
			}
			if ref.at < 0 || end < 0 {
				dynamic.add("unsure place "+text, ref.gap)
			} else {
				reads = append(reads, envReceiver{start: ref.at, end: end, direct: !ref.alone, positional: true, member: ref.member, text: text})
			}
		}
		for _, ref := range a.names { // const {A} = {...process.env}
			if ref.name == "" || !add(ref.name, true) {
				dynamic.add("{...} = copy", ref.gap)
			}
		}
		for _, k := range a.keys {
			if ref := a.refs[k[0]]; ref.at >= 0 {
				keys[ref.at] = a.strs[k[1]]
			}
		}
		for _, call := range a.calls {
			lookups = append(lookups, a.helperCall(src, start, call, add, families, dynamic)...)
		}
	}
	return reads, keys, lookups, load, starts
}

// helperCall adds the entry of each key argument of a helper call: a string or
// a constant names a variable, other text reads as a bracket key. It leaves a
// helper named for env with a template of placeholders to envHelperRE.
func (a *envAST) helperCall(src string, start int, call envASTCall, add func(string, bool) bool, families, dynamic envUses) (lookups []envLookup) {
	name, at := call.fn.name, call.at+start
	if call.fn.v != nil {
		name, at = string(call.fn.v.Data), a.refs[call.ref].at
		if at < 0 {
			at = a.refs[call.ref].gap
			dynamic.add("unsure place "+name, at)
		}
	}
	key := envTrailingDigits.ReplaceAllString(name, "$1") + "(...)"
	envNamed := strings.Contains(name, "env") || strings.Contains(name, "Env")
	for _, n := range call.places {
		var arg js.IExpr
		spread := false
		for i := 0; i <= n && i < len(call.args) && !spread; i++ {
			arg, spread = call.args[i].Value, call.args[i].Rest
		}
		if n >= len(call.args) && !spread {
			continue // fewer arguments
		}
		template, isTemplate := arg.(*js.TemplateExpr)
		value, isString := envLiteralString(arg)
		switch v, isVar := arg.(*js.Var); {
		case spread:
			dynamic.add(key, at)
		case n == 0 && envNamed && !call.optional && isTemplate && template.Tag == nil && len(template.List) > 0:
		case isString:
			add(value, true)
		case isVar:
			if value, ok := a.constant(v); ok && add(value, false) {
				continue
			} else if lookup, ok := parseEnvKey(string(v.Data), at, true, true, add, families, dynamic); ok {
				lookups = append(lookups, lookup)
			}
		default:
			text, ok := "", false
			if open := envSkipForward(src, at+len(name)); open < len(src) {
				for open < len(src) && (src[open] == ')' || strings.HasPrefix(src[open:], "?.")) {
					open = envSkipForward(src, open+1+strings.Count(src[open:open+1], "?"))
				}
				if open < len(src) && src[open] == '(' {
					text, ok = envArgument(src, open, n)
				}
			}
			if !ok || len(text) > envKeyLimit {
				dynamic.add(key, at)
			} else if lookup, ok := parseEnvKey(text, at, true, true, add, families, dynamic); ok {
				lookups = append(lookups, lookup)
			}
		}
	}
	return lookups
}

// envLoadExts are the extensions of a file that a load may name. Node runs
// any other file, an extensionless one too, as JavaScript, and the scan reads
// only .js, .mjs and .cjs files.
var envLoadExts = []string{".js", ".cjs", ".mjs", ".json", ".node"}

// envLoader returns how the callee name takes the file it loads or runs: m a
// module (require in any form, import()), f a path (fork, Worker), p a
// program (spawn, execFile) and d dlopen, or 0.
func envLoader(name string) byte {
	name = strings.Trim(name, "_$0123456789")
	switch {
	case strings.HasSuffix(strings.ToLower(name), "require"):
		return 'm'
	case name == "fork" || name == "Worker":
		return 'f'
	case name == "spawn" || name == "spawnSync" || name == "execFile" || name == "execFileSync":
		return 'p'
	case name == "dlopen":
		return 'd'
	}
	return 0
}

// envLoadCheck walks a parsed file for its first load (envLoader, and import
// or export ... from) whose target, or a path in the arguments of a program,
// is a string that a literal or a constant gives (loadTexts) and that
// envLoadAllowed refuses, and for each env object site (object).
type envLoadCheck struct {
	a        *envAST
	file     string // the path of the file in the bundle
	refused  string
	browser  map[any]bool // a function that a page or osascript runs (envPageCalls)
	pages    int          // how many of them the walk is in
	callees  map[js.IExpr]bool
	sites    []envSite
	aliases  map[*js.Var]byte   // what a variable may be bound to (envLoaderKind)
	named    map[string]byte    // what an import binds a name to
	edges    []envAlias         // what each variable is bound to
	modules  map[string]bool    // a name bound to node:module (nodeModule)
	written  map[js.IExpr]bool  // a member an assignment sets, which binding does not read
	environs map[js.INode]bool  // what a held /proc/*/environ path holds
	folded   map[js.INode]bool  // what an outer path took in (environ)
	protos   map[*js.Var]string // the built-in prototype a variable may hold (protoOf)
	runs     map[int]string     // what a declared variable, by the offset of its name, runs (runOf)
	imports  map[string]string  // what an import binds a name to run; the parser declares no import
	anchor   int                // the end of the last literal that the walk passed (at)
	seen     map[string]int     // how many names of each the walk passed since
	scanned  int                // how far place read the text since anchor
	found    map[string][]int   // the identifiers of each name that it read there
	// ranModules holds runModule's answers once the bindings are all made.
	ranModules map[js.IExpr]string
}

// envSite is a dynamic entry key and the offset of its use in the file.
type envSite struct {
	key string
	at  int
}

// Enter checks n, then walks a call or new from its callee on, in the order of
// the text, so that place finds each name.
func (c *envLoadCheck) Enter(n js.INode) js.IVisitor {
	if c.enter(n) == nil {
		return nil
	}
	switch n := n.(type) {
	case *js.CallExpr:
		js.Walk(c, n.X)
		js.Walk(c, &n.Args)
	case *js.NewExpr:
		js.Walk(c, n.X)
		if n.Args != nil {
			js.Walk(c, n.Args)
		}
	default:
		return c
	}
	return nil
}

func (c *envLoadCheck) enter(n js.INode) js.IVisitor {
	if c.refused != "" || c.shim(n) {
		return nil
	}
	defer c.pass(n)
	c.run(n)
	if call, ok := n.(*js.CallExpr); ok {
		if _, y := envMember(envUnwrap(call.X)); envPageCalls[c.key(y)] || envPageCalls[envPath(call.X)] {
			for _, arg := range call.Args.List {
				if page := envFunc(arg.Value); page != nil {
					c.browser[page] = true
				}
			}
		}
	}
	if c.browser[envFunc(n)] {
		c.pages++
	}
	c.object(n)
	c.child(n)
	if c.hooks(n); c.refused != "" {
		return nil
	}
	if c.escape(n); c.refused != "" {
		return nil
	}
	kind, args, name := byte(0), []js.IExpr(nil), ""
	switch n := n.(type) {
	case *js.ImportStmt:
		kind, args = 'm', []js.IExpr{&js.LiteralExpr{TokenType: js.StringToken, Data: n.Module}}
	case *js.ExportStmt:
		if n.Module != nil {
			kind, args = 'm', []js.IExpr{&js.LiteralExpr{TokenType: js.StringToken, Data: n.Module}}
		}
	case *js.CallExpr:
		name = envPath(envUnwrap(n.X))
		if x, ok := n.X.(*js.LiteralExpr); ok && x.TokenType == js.ImportToken {
			name = "import"
		} else if inner, ok := envUnwrap(n.X).(*js.CallExpr); ok && envLoader(envPath(envUnwrap(inner.X))[strings.LastIndexByte(envPath(envUnwrap(inner.X)), '.')+1:]) == 'm' {
			name = "require" // createRequire(url)(path)
		}
		for _, arg := range n.Args.List {
			args = append(args, arg.Value)
		}
		if list, ok := c.form(n); ok {
			name, args = "require", list
		}
	case *js.NewExpr:
		name = envPath(envUnwrap(n.X))
		for i := 0; n.Args != nil && i < len(n.Args.List); i++ {
			args = append(args, n.Args.List[i].Value)
		}
	}
	if call, ok := n.(*js.CallExpr); ok && c.ran(call.X) != "" { // import {spawn as s} from "node:child_process"
		name = c.ran(call.X)
	}
	if name = name[strings.LastIndexByte(name, '.')+1:]; name == "import" {
		kind = 'm'
	} else if strings.EqualFold(strings.Trim(name, "_$0123456789"), "createRequire") {
		// A require from a base outside the file loads its relative targets
		// from there, which the check cannot place.
		for i := 0; i < len(args) && i < 1; i++ {
			c.a.loadTexts(args[i], 0, func(text string, whole bool) {
				if c.refused == "" && whole && (strings.HasPrefix(text, "/") || strings.HasPrefix(text, `\`) || envSchemeRE.MatchString(text)) {
					c.refused = fmt.Sprintf("%s(%q)", name, text)
				}
			})
		}
		if c.refused != "" {
			return nil
		}
		return c
	} else if name != "" {
		kind = envLoader(name)
	}
	if kind == 0 {
		return c
	} else if kind == 'p' || kind == 'f' {
		c.options(n, kind)
	}
	target := map[byte]int{'d': 1}[kind]
	node := kind == 'p' && len(args) > 0 && c.node(args[0])
	if node { // a Node child need not start with the env guard
		c.hold("run node child", n)
	}
	for i, arg := range args {
		texts, list := map[string]bool{}, []js.IExpr{arg}
		if array, ok := arg.(*js.ArrayExpr); ok && kind == 'p' && i == 1 {
			list = nil
			for _, element := range array.List {
				list = append(list, element.Value)
			}
		} else if i != target {
			continue
		} else if (kind == 'm' || kind == 'd') && c.a.loadOpen(arg, 0) {
			c.hold("run load (computed)", arg) // a name that the check cannot read
		}
		file := c.file
		if (kind == 'f' || kind == 'd') && !envFileRelative(arg) {
			file = "" // a plain path is the working directory's
		}
		heads := map[string]bool{}
		for _, e := range list {
			c.a.loadTexts(e, 0, func(text string, whole bool) { texts[text] = texts[text] || whole })
			if kind != 'p' {
				c.a.loadHeads(e, 0, func(head string) { heads[head] = true })
			}
		}
		for _, text := range slices.Sorted(maps.Keys(texts)) {
			if kind == 'm' && envRunModules[strings.TrimPrefix(text, "node:")] {
				c.hold("run load "+strings.TrimPrefix(text, "node:"), arg)
			}
			if hold, ok := c.judge(text, texts[text], kind, i == target, node, file); !c.take(name, text, arg, hold, ok) {
				return nil
			}
		}
		for _, head := range slices.Sorted(maps.Keys(heads)) {
			if hold, ok := c.judgeHead(head, file); !c.take(name, head+"...", arg, hold, ok) {
				return nil
			}
		}
	}
	return c
}

func (c *envLoadCheck) Exit(n js.INode) {
	if c.browser[envFunc(n)] {
		c.pages--
	}
}

// options holds for review each options argument of spawn, execFile, fork
// or Worker that is not a plain object literal (a variable, a call, a spread,
// a computed key or a getter), as it may carry any env, and the one object
// that ChildProcess#spawn takes, with its envPairs. The second argument of a
// spawn or execFile with three is its argument list, and of one with two it
// is held unless it is an array literal, as it may be either. A literal execArgv must
// pass envProgramAllowed for Node, and any other execArgv is held.
func (c *envLoadCheck) options(n js.INode, kind byte) {
	var list []js.Arg
	switch n := n.(type) {
	case *js.CallExpr:
		list = n.Args.List
	case *js.NewExpr:
		if n.Args != nil {
			list = n.Args.List
		}
	}
	for i, arg := range list {
		value := envUnwrap(arg.Value)
		_, array := value.(*js.ArrayExpr)
		object, _ := value.(*js.ObjectExpr)
		switch {
		case arg.Rest:
			c.hold("options ..."+c.a.summary(arg.Value, 0), arg.Value)
		case i == 0 && kind == 'p' && object != nil: // ChildProcess#spawn({file, args, envPairs})
			c.hold("options "+c.a.summary(arg.Value, 0), arg.Value)
		case i == 0 || i == 1 && kind == 'p' && (array || len(list) > 2) || i == 1 && kind == 'f' && array || envPlainValue(value):
		case object == nil:
			c.hold("options "+c.a.summary(arg.Value, 0), arg.Value)
		default:
			for _, property := range object.List { // a spread or a method has no Name
				if property.Name == nil || property.Name.IsComputed() {
					c.hold("options "+c.a.summary(arg.Value, 0), arg.Value)
					break
				}
				key := c.key(c.propertyKey(property.Name))
				if envRunOptions[key] {
					c.hold("run option "+key, property.Name)
				} else if x, y := envMember(envUnwrap(property.Value)); key == "execArgv" && kind == 'f' && (!c.processOnly(x) || c.key(y) != "execArgv") {
					c.hold("run execArgv "+c.a.summary(property.Value, 0), property.Name) // not the env guard's own
				}
			}
		}
	}
}

// envRunOptions are the options of spawn, execFile, fork or Worker that run
// a shell, another program as Node, or a string as code.
var envRunOptions = map[string]bool{"shell": true, "execPath": true, "argv0": true, "eval": true}

// envPlainValue reports whether e is a literal other than a string, or
// undefined.
func envPlainValue(e js.IExpr) bool {
	switch n := e.(type) {
	case *js.LiteralExpr:
		return n.TokenType != js.StringToken && n.TokenType != js.ThisToken
	case *js.Var:
		return string(n.Data) == "undefined"
	}
	return false
}

// child holds for review what may change a child's env or how Node starts
// it: an envPairs member or key, process.binding or _linkedBinding, a write
// of process.env (write), a call that takes process.env itself (envEnvCalls
// aside), a NODE_OPTIONS or
// execArgv key, member, Reflect.set, defineProperty or fromEntries pair set
// to anything but a literal, and a read of /proc/*/environ, the whole
// environment. A literal NODE_OPTIONS or
// execArgv must pass envProgramAllowed for Node.
func (c *envLoadCheck) child(n js.INode) {
	c.binding(n)
	switch n := n.(type) {
	case *js.CallExpr:
		c.environ(n) // path.join("/proc", pid, "environ")
		path := envTrailingDigits.ReplaceAllString(envPath(envUnwrap(n.X)), "$1")
		for _, arg := range n.Args.List {
			if !envEnvCalls[path] && c.a.is(c.a.of(arg.Value), envKindEnv) {
				c.hold("pass process.env to "+cmp.Or(path, "a call"), arg.Value)
			}
		}
		if envWrites[path] && envArg(n, 0) != nil && c.a.is(c.a.of(envArg(n, 0)), envKindEnv) {
			c.hold("write process.env by "+path, n)
		}
		c.protoCall(n, path)
		switch path {
		case "Reflect.set": // Reflect.set(env, "NODE_OPTIONS", v)
			c.flag(c.text(envArg(n, 1)), envArg(n, 2), n)
		case "Object.defineProperty", "Reflect.defineProperty":
			c.flag(c.text(envArg(n, 1)), nil, n)
		case "Object.fromEntries": // Object.fromEntries([["NODE_OPTIONS", v]])
			list, _ := envUnwrap(envArg(n, 0)).(*js.ArrayExpr)
			for i := 0; list != nil && i < len(list.List); i++ {
				if pair, ok := envUnwrap(list.List[i].Value).(*js.ArrayExpr); ok && len(pair.List) >= 2 { // fromEntries takes the first two
					c.flag(c.text(pair.List[0].Value), pair.List[1].Value, pair)
				}
			}
		}
	case *js.Property:
		if n.Name != nil {
			c.flag(c.key(c.propertyKey(n.Name)), n.Value, n.Value)
		}
	case *js.UnaryExpr:
		if n.Op == js.DeleteToken || n.Op == js.PreIncrToken || n.Op == js.PreDecrToken || n.Op == js.PostIncrToken || n.Op == js.PostDecrToken {
			c.write(n.X, n)
			c.protoWrite(n.X, n)
		}
	case *js.ForInStmt: // for (process.env.NODE_OPTIONS in o)
		c.loopTarget(n.Init, n, true)
	case *js.ForOfStmt: // for (process.env.NODE_OPTIONS of list)
		c.loopTarget(n.Init, n, true)
	case *js.BinaryExpr:
		if slices.Contains(envAssignOps, n.Op) {
			c.write(n.X, n)
			envTargets(n.X, func(member js.IExpr) { c.protoWrite(member, n) })
			if _, y := envMember(envUnwrap(n.X)); y != nil {
				value := n.Y
				if n.Op != js.EqToken {
					value = nil // += and the like add to what is there
				}
				c.flag(c.key(y), value, n)
			} else if n.Op == js.EqToken { // [process.env.NODE_OPTIONS] = list
				c.loopTarget(n.X, n, false)
			}
		} else if n.Op == js.AddToken {
			c.environ(n) // "/proc/self/" + "environ"
		}
	case *js.NewExpr:
		c.environ(n) // new URL("file:///proc/self/environ")
	case *js.ArrayExpr:
		c.environ(n) // [47, 112, ...].map(c => String.fromCharCode(c))
	case *js.DotExpr:
		if y, _ := envName(n.Y); string(y) == "envPairs" {
			c.hold("envPairs", n)
		}
		c.environ(n)
	case *js.LiteralExpr:
		if text := string(n.Data); !c.environ(n) && n.TokenType == js.StringToken {
			c.pair(text[1:len(text)-1], n)
		}
	case *js.TemplateExpr:
		if c.environ(n) {
		} else if len(n.List) > 0 && strings.HasPrefix(string(n.List[0].Value), "`NODE_OPTIONS=") {
			c.hold("NODE_OPTIONS=...", n)
		} else if len(n.List) == 0 {
			c.pair(strings.Trim(string(n.Tail), "`"), n)
		}
	}
}

// envWrites are the calls that set, define or delete a key of their first
// argument, or replace its prototype.
var envWrites = map[string]bool{"Object.assign": true, "Object.defineProperty": true, "Object.defineProperties": true, "Object.setPrototypeOf": true, "Reflect.set": true, "Reflect.defineProperty": true, "Reflect.deleteProperty": true, "Reflect.setPrototypeOf": true}

// write holds an assignment, delete, ++ or -- of x when it is process.env, a
// key of it, or such a target in a pattern: the env guard fixes the names
// that Gemini started with, but Gemini's own write of one changes what it and
// each child reads.
func (c *envLoadCheck) write(x js.IExpr, at js.INode) {
	switch n := envUnwrap(x).(type) {
	case *js.ObjectExpr:
		for _, property := range n.List {
			c.write(property.Value, at)
		}
		return
	case *js.ArrayExpr:
		for _, element := range n.List {
			c.write(element.Value, at)
		}
		return
	case *js.BinaryExpr:
		if n.Op == js.EqToken { // a default in a pattern
			c.write(n.X, at)
		}
		return
	}
	if _, local := envUnwrap(x).(*js.Var); local { // a variable that held process.env now holds another
	} else if c.a.is(c.a.of(x), envKindEnv) {
		c.hold("write process.env", at)
	} else if object, y := envMember(envUnwrap(x)); y != nil && c.a.is(c.a.of(object), envKindEnv) {
		c.hold("write process.env."+cmp.Or(c.memberKey(envUnwrap(x)), "[...]"), at)
	}
}

// envProtoOwners are the global constructors whose prototype each object of
// their kind reads: a write to one reaches Node's own objects, Gemini's and
// the options a child is spawned with. A name that ends in Array is one too.
var envProtoOwners = map[string]bool{"Object": true, "Array": true, "Function": true, "String": true, "Number": true, "Boolean": true, "Symbol": true, "BigInt": true, "Promise": true, "RegExp": true, "Date": true, "Map": true, "Set": true, "WeakMap": true, "WeakSet": true, "WeakRef": true, "Iterator": true, "AsyncIterator": true, "EventEmitter": true, "Buffer": true, "URL": true, "URLSearchParams": true, "ArrayBuffer": true, "SharedArrayBuffer": true, "DataView": true, "Error": true, "TypeError": true, "RangeError": true, "SyntaxError": true, "ReferenceError": true, "EvalError": true, "URIError": true, "AggregateError": true}

// envProtoKeys are the keys of a built-in prototype, past Object's and
// EventEmitter's (any key), whose write the scan holds: what process or a
// spawn, fork or Worker reads off an object, how a promise resolves and the
// chain itself; an index and a computed key are held too. A polyfill's
// method (includes, flat, Function's once) is not one.
var envProtoKeys = envProcessMembers + " shell env cwd stdio detached uid gid argv0 windowsHide windowsVerbatimArguments serialization envPairs file args signal timeout killSignal maxBuffer input workerData resourceLimits eval then constructor __proto__ prototype "

// protoOf returns the built-in prototype that e may be: Name.prototype of
// envProtoOwners, of a global's, or of any .constructor, one that
// getPrototypeOf or __proto__ returns ("?", any object's), or one that a
// variable holds (settleProtos); or "".
func (c *envLoadCheck) protoOf(e js.IExpr) string {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return c.protos[envRoot(n)]
	case *js.CallExpr:
		if path := envPath(envUnwrap(n.X)); strings.HasSuffix(path, "getPrototypeOf") {
			return "?"
		}
	case *js.DotExpr, *js.IndexExpr:
		x, y := envMember(n)
		switch c.key(y) {
		case "__proto__":
			return "?"
		case "prototype":
			owner := envPath(envUnwrap(x))
			owner = owner[strings.LastIndexByte(owner, '.')+1:]
			if _, k := envMember(envUnwrap(x)); k != nil && c.key(k) == "constructor" {
				return "?"
			}
			if envProtoOwners[owner] || strings.HasSuffix(owner, "Array") && owner != "" {
				return owner
			}
		}
	}
	return ""
}

// settleProtos finds each variable that a declaration, an assignment, a
// pattern or a call of a function in the file, for its parameter, binds to a
// built-in prototype (protoOf), through other such variables too, so that
// const op = Object.prototype; op.shell = v holds.
func (c *envLoadCheck) settleProtos(ast *js.AST) {
	type edge struct {
		v *js.Var
		e js.IExpr
		x js.IExpr // with e "prototype": a pattern's {prototype: p} = x
	}
	var edges []edge
	var bind func(b js.IBinding, e js.IExpr)
	bind = func(b js.IBinding, e js.IExpr) {
		switch b := b.(type) {
		case *js.Var:
			edges = append(edges, edge{b, e, nil})
		case *js.BindingObject:
			for _, item := range b.List {
				if key := c.key(c.propertyKey(item.Key)); key == "prototype" || key == "__proto__" {
					edges = append(edges, edge{nil, nil, nil})
					if v, ok := item.Value.Binding.(*js.Var); ok && e != nil {
						edges[len(edges)-1] = edge{v, &js.DotExpr{X: e, Y: js.LiteralExpr{TokenType: js.IdentifierToken, Data: []byte(key)}}, nil}
					}
				}
			}
		}
	}
	params := map[envParam][]*js.Var{} // a function's parameters, by place
	for v, param := range c.a.params {
		params[param] = append(params[param], v)
	}
	js.Walk(envVisit(func(n js.INode) {
		switch n := n.(type) {
		case *js.CallExpr: // f(Object.prototype) binds f's parameter to it
			if fn := envCallFn(n.X); fn.v != nil { // a function by its variable, not a method by its name
				for i, arg := range n.Args.List {
					for _, v := range params[envParam{fn, i}] {
						if !arg.Rest {
							edges = append(edges, edge{v, arg.Value, nil})
						}
					}
				}
			}
		case *js.BindingElement:
			if n.Default != nil {
				bind(n.Binding, n.Default)
			}
		case *js.BinaryExpr:
			if v, ok := envUnwrap(n.X).(*js.Var); ok && envAssign(n.Op) {
				edges = append(edges, edge{v, n.Y, nil})
			}
		}
	}), ast)
	for changed := true; changed; {
		changed = false
		for _, edge := range edges {
			if edge.v == nil {
				continue
			}
			if label := c.protoOf(edge.e); label != "" && c.protos[envRoot(edge.v)] != label {
				if c.protos[envRoot(edge.v)] != "" {
					label = "?" // two prototypes: hold every key
				}
				if c.protos[envRoot(edge.v)] != label {
					c.protos[envRoot(edge.v)], changed = label, true
				}
			}
		}
	}
}

// envVisit walks a tree, calling f on each node.
type envVisit func(js.INode)

func (f envVisit) Enter(n js.INode) js.IVisitor { f(n); return f }
func (envVisit) Exit(js.INode)                  {}

// protoKey holds a write of key, "" for one the scan cannot read, to a
// built-in prototype: any key of Object's, EventEmitter's or an unknown one,
// and a key of envProtoKeys or an index of another's.
func (c *envLoadCheck) protoKey(object js.IExpr, key string, at js.INode, site int) {
	label := c.protoOf(object)
	if label == "" {
		return
	}
	_, index := strconv.Atoi(key)
	if label == "Object" || label == "EventEmitter" || label == "?" || key == "" || index == nil || strings.Contains(envProtoKeys, " "+key+" ") {
		if site < 0 {
			site = c.protoAt(object, at)
		}
		c.sites = append(c.sites, envSite{"prototype written", site})
	}
}

// protoAt returns where a prototype write is held: at the . or [ of the
// .prototype, ["prototype"] or .__proto__ that its object ends in, or at a
// getPrototypeOf, where envProtoWrites places the same write, so that one
// write counts once; and at the write itself for an alias.
func (c *envLoadCheck) protoAt(object js.IExpr, at js.INode) int {
	var name []byte
	switch n := envUnwrap(object).(type) {
	case *js.DotExpr:
		name, _ = envName(n.Y)
	case *js.IndexExpr:
		name, _ = envName(n.Y)
	case *js.CallExpr:
		if d, ok := envUnwrap(n.X).(*js.DotExpr); ok {
			name, _ = envName(d.Y)
		} else if v, ok := envUnwrap(n.X).(*js.Var); ok {
			name = v.Data
		}
		if offset := c.a.offset(name); offset >= 0 && string(name) == "getPrototypeOf" {
			return offset
		}
		return c.at(at)
	}
	offset := c.a.offset(name)
	if offset < 0 {
		return c.at(at)
	}
	for offset > 0 && strings.IndexByte(" \t\n\r", c.a.buf[offset-1]) >= 0 {
		offset--
	}
	if offset > 0 && (c.a.buf[offset-1] == '.' || c.a.buf[offset-1] == '[') {
		return offset - 1
	}
	return c.at(at)
}

// protoWrite holds an assignment, delete, ++ or -- of a member of a
// built-in prototype (protoKey).
func (c *envLoadCheck) protoWrite(x js.IExpr, at js.INode) {
	if object, y := envMember(envUnwrap(x)); y != nil {
		c.protoKey(object, c.memberName(envUnwrap(x)), at, -1)
	}
}

// memberName returns the key of a member, a dot's name or the text that a
// bracket's key folds to, or "" for one the scan cannot read.
func (c *envLoadCheck) memberName(e js.IExpr) string {
	switch n := e.(type) {
	case *js.DotExpr:
		if _, private := n.Y.(*js.Var); !private {
			return c.key(n.Y)
		}
	case *js.IndexExpr:
		if path := envPath(envUnwrap(n.Y)); strings.HasPrefix(path, "Symbol.") {
			return path // a well-known symbol, a key like a name
		}
		return c.text(n.Y)
	}
	return ""
}

// protoCall holds a call that writes a built-in prototype: Object.assign,
// defineProperty, defineProperties, Reflect.set and deleteProperty of its
// keys, setPrototypeOf of it, and its __defineGetter__ or __defineSetter__.
func (c *envLoadCheck) protoCall(n *js.CallExpr, path string) {
	keys := func(e js.IExpr) []string { // the keys an object literal gives, "" for any other
		object, ok := envUnwrap(e).(*js.ObjectExpr)
		if !ok {
			return []string{""}
		}
		var list []string
		for _, property := range object.List {
			switch {
			case property.Spread || property.Name == nil:
				list = append(list, "")
			case property.Name.IsComputed() && strings.HasPrefix(envPath(envUnwrap(property.Name.Computed)), "Symbol."):
				list = append(list, envPath(envUnwrap(property.Name.Computed)))
			case property.Name.IsComputed():
				list = append(list, c.text(property.Name.Computed))
			default:
				list = append(list, c.key(&property.Name.Literal))
			}
		}
		return list
	}
	var object js.IExpr
	var list []string
	switch path {
	case "Object.assign":
		object = envArg(n, 0)
		for i := 1; i < len(n.Args.List); i++ {
			if n.Args.List[i].Rest {
				list = append(list, "")
			} else {
				list = append(list, keys(n.Args.List[i].Value)...)
			}
		}
	case "Object.defineProperty", "Reflect.defineProperty", "Reflect.set", "Reflect.deleteProperty":
		object, list = envArg(n, 0), []string{c.text(envArg(n, 1))}
	case "Object.defineProperties":
		object, list = envArg(n, 0), keys(envArg(n, 1))
	case "Object.setPrototypeOf", "Reflect.setPrototypeOf":
		object, list = envArg(n, 0), []string{""}
	default:
		if d, ok := envUnwrap(n.X).(*js.DotExpr); ok {
			if method, _ := envName(d.Y); string(method) == "__defineGetter__" || string(method) == "__defineSetter__" {
				object, list = d.X, []string{c.text(envArg(n, 0))}
			}
		}
	}
	if object == nil {
		return
	}
	site := -1 // where envEvalRE holds the same call, so that it counts once
	if d, ok := envUnwrap(n.X).(*js.DotExpr); ok {
		method, _ := envName(d.Y)
		owner, _ := envUnwrap(d.X).(*js.Var)
		switch {
		case string(method) == "__defineGetter__":
			site = max(0, c.a.offset(method)-1)
		case owner != nil && envPath(envUnwrap(object)) == "Object.prototype" && (string(method) == "assign" || strings.HasPrefix(string(method), "defineProperties") || string(method) == "defineProperty") && c.a.offset(owner.Data) >= 0:
			site = max(0, c.a.offset(owner.Data)-1)
		}
	}
	for _, key := range list {
		c.protoKey(object, key, n, site)
	}
}

// loopTarget holds what a for-in or for-of target, or a pattern of an
// assignment, writes, with a value that the scan cannot read: process.env,
// a key of it, and NODE_OPTIONS or execArgv of anything. A declaration only
// binds local names.
func (c *envLoadCheck) loopTarget(x js.IExpr, at js.INode, loop bool) {
	if _, local := x.(*js.VarDecl); local || x == nil {
		return
	}
	if loop { // an assignment's own case holds its write
		c.write(x, at)
		envTargets(x, func(member js.IExpr) { c.protoWrite(member, at) })
	}
	envTargets(x, func(member js.IExpr) {
		if _, y := envMember(member); y != nil {
			c.flag(c.key(y), nil, at)
		}
	})
}

// envTargets calls f on each member that a target or a pattern writes.
func envTargets(x js.IExpr, f func(js.IExpr)) {
	switch n := envUnwrap(x).(type) {
	case *js.ObjectExpr:
		for _, property := range n.List {
			if property.Value != nil {
				envTargets(property.Value, f)
			}
		}
	case *js.ArrayExpr:
		for _, element := range n.List {
			if element.Value != nil {
				envTargets(element.Value, f)
			}
		}
	case *js.BinaryExpr:
		if n.Op == js.EqToken { // a default in a pattern
			envTargets(n.X, f)
		}
	default:
		if _, y := envMember(n); y != nil {
			f(n)
		}
	}
}

// binding holds a read of process.binding or process._linkedBinding, which
// reach Node's internals past the child_process module, and of a member of
// envProcessRuns: a member, or a key of a pattern that takes process apart.
func (c *envLoadCheck) binding(n js.INode) {
	var keys []string
	switch n := n.(type) {
	case *js.DotExpr, *js.IndexExpr:
		if x, y := envMember(n.(js.IExpr)); c.processOnly(x) && !c.written[n.(js.IExpr)] {
			keys = append(keys, c.key(y))
		}
	case *js.BindingElement:
		if pattern, ok := n.Binding.(*js.BindingObject); ok && n.Default != nil && c.processOnly(n.Default) {
			for _, item := range pattern.List {
				keys = append(keys, c.key(c.propertyKey(item.Key)))
			}
		}
	case *js.BinaryExpr:
		if _, y := envMember(n.X); y != nil && n.Op == js.EqToken { // process.binding = shim
			c.written[n.X] = true
		}
		if pattern, ok := envUnwrap(n.X).(*js.ObjectExpr); ok && envAssign(n.Op) && c.processOnly(n.Y) {
			for _, item := range pattern.List {
				keys = append(keys, c.key(c.propertyKey(item.Name)))
			}
		}
	}
	if slices.Contains(keys, "binding") || slices.Contains(keys, "_linkedBinding") {
		c.hold("process binding", n)
	}
	for _, key := range keys {
		if envProcessRuns[key] {
			c.hold("run process."+key, n)
		}
	}
}

// envProcessRuns are the members of process that start Node's inspector (a
// signal to a process, _debugProcess), replace the process with another
// program, load a native addon or an env file, or hand out a built-in module
// by a name (getBuiltinModule).
var envProcessRuns = map[string]bool{"kill": true, "_kill": true, "execve": true, "_debugProcess": true, "_debugEnd": true, "dlopen": true, "loadEnvFile": true, "getBuiltinModule": true}

// processOnly reports whether x is a process object (envProcessObject), or
// a variable that may hold one, and not its env.
func (c *envLoadCheck) processOnly(x js.IExpr) bool {
	_, y := envMember(envUnwrap(x))
	name, _ := envName(y)
	return string(name) != "env" && (envProcessObject(x) || c.a.is(c.a.of(x), envKindProcess))
}

// pair checks a NODE_OPTIONS=value text, as a child's env pair, an
// argument such as docker's --env or a shell command gives it: each option of
// the value, quoted or up to a space, must pass envProgramAllowed for Node,
// and a text that names no value, as before a +, is held.
func (c *envLoadCheck) pair(text string, at js.INode) {
	value, ok := strings.CutPrefix(text, "NODE_OPTIONS=")
	if !ok {
		return
	}
	if quote := strings.IndexAny(value, `"'`); quote == 0 {
		value, _, _ = strings.Cut(value[1:], value[:1])
	} else {
		value, _, _ = strings.Cut(value, " ")
	}
	if strings.TrimSpace(value) == "" {
		c.hold("NODE_OPTIONS=...", at)
	}
	for _, option := range strings.Fields(value) {
		if !envProgramAllowed(option, true, false, true) && c.refused == "" {
			c.refused = fmt.Sprintf("NODE_OPTIONS(%q)", option)
		}
	}
}

// environ holds a read of /proc/*/environ once, at the outermost string,
// template, + or call that builds one (pathText), or array of char codes,
// read either way round, and reports whether n is such a path or a part of
// one. Each part that it folds is not read again on
// its own, so "/proc/" + pid in "/proc/" + pid + "/stat" holds nothing.
func (c *envLoadCheck) environ(n js.IExpr) bool {
	if c.folded[n] {
		return c.environs[n]
	}
	parts := map[js.INode]bool{}
	hit := false
	for _, raw := range []bool{false, true} {
		text := c.pathText(n, raw, parts, 0)
		if bytes, ok := envBytes(n); ok {
			text = bytes // char codes, however they are made text
		}
		reversed := []rune(text)
		slices.Reverse(reversed)
		for _, form := range []string{text, string(reversed)} {
			hit = hit || envEnvironText(form) || envEnvironText(envPercentDecode(form))
		}
	}
	for part := range parts {
		c.folded[part] = true
		c.environs[part] = hit
	}
	if hit {
		c.hold("read /proc/*/environ", n)
	}
	return hit
}

// envGap stands in a text for a part that the scan cannot read.
const envGap = "\x00"

// pathText returns the text that e builds, with envGap for each part that the
// scan cannot read, and adds each node that it folds to parts: a string, its
// escapes decoded; a number; a constant; a template, cooked or, with raw or
// a String.raw tag, raw; a +; String, decodeURI, fileURLToPath and the like
// of one; String.fromCharCode of numbers; atob and Buffer.from of a literal;
// .toString() and .concat; an array's join; join and resolve of anything else,
// a gap first, as path.join is; and a URL, its href and pathname.
func (c *envLoadCheck) pathText(e js.IExpr, raw bool, parts map[js.INode]bool, depth int) string {
	e = envUnwrap(e)
	if depth > 32 {
		return envGap
	}
	text := envGap
	switch n := e.(type) {
	case *js.LiteralExpr:
		switch {
		case n.TokenType == js.StringToken:
			text = envCooked(string(n.Data[1 : len(n.Data)-1]))
		case n.TokenType == js.DecimalToken || n.TokenType == js.IntegerToken:
			text = string(n.Data)
		default:
			return envGap
		}
	case *js.Var:
		value, ok := c.a.constant(n)
		if !ok {
			return envGap
		}
		text = value
	case *js.TemplateExpr:
		cooked := !raw && (n.Tag == nil || envPath(n.Tag) != "String.raw")
		var b strings.Builder
		for _, part := range n.List {
			b.WriteString(envQuasi(part.Value, cooked))
			b.WriteString(c.pathText(part.Expr, raw, parts, depth+1))
		}
		b.WriteString(envQuasi(n.Tail, cooked))
		text = b.String()
	case *js.BinaryExpr:
		if n.Op != js.AddToken {
			return envGap
		}
		text = c.pathText(n.X, raw, parts, depth+1) + c.pathText(n.Y, raw, parts, depth+1)
	case *js.CallExpr:
		called, ok := c.callText(n, raw, parts, depth)
		if !ok {
			return envGap
		}
		text = called
	case *js.NewExpr:
		if !strings.HasSuffix(envPath(envUnwrap(n.X)), "URL") || n.Args == nil || len(n.Args.List) == 0 {
			return envGap
		}
		text = c.pathText(n.Args.List[0].Value, raw, parts, depth+1)
		if len(n.Args.List) > 1 { // new URL(path, base)
			text = c.pathText(n.Args.List[1].Value, raw, parts, depth+1) + "/" + text
		}
	case *js.DotExpr:
		if y, _ := envName(n.Y); string(y) != "href" && string(y) != "pathname" {
			return envGap
		}
		text = c.pathText(n.X, raw, parts, depth+1)
	default:
		return envGap
	}
	parts[e] = true
	return text
}

// callText returns the text that a call of envPathCalls, String.fromCharCode,
// atob, Buffer.from, toString, concat, join or resolve builds (pathText).
func (c *envLoadCheck) callText(n *js.CallExpr, raw bool, parts map[js.INode]bool, depth int) (string, bool) {
	args := n.Args.List
	arg := func(i int) string {
		if i >= len(args) || args[i].Rest {
			return envGap
		}
		return c.pathText(args[i].Value, raw, parts, depth+1)
	}
	joined := func(list []js.IExpr, sep string) string {
		texts := make([]string, len(list))
		for i, item := range list {
			texts[i] = envGap
			if item != nil {
				texts[i] = c.pathText(item, raw, parts, depth+1)
			}
		}
		return strings.Join(texts, sep)
	}
	values := func() []js.IExpr {
		list := make([]js.IExpr, len(args))
		for i, a := range args {
			if !a.Rest {
				list[i] = a.Value
			}
		}
		return list
	}
	path := envPath(envUnwrap(n.X))
	name := path[strings.LastIndexByte(path, '.')+1:]
	switch {
	case envPathCalls[name] && len(args) > 0:
		return envPercentDecode(arg(0)), true
	case path == "String.fromCharCode" || path == "String.fromCodePoint":
		var text []rune
		for _, a := range args {
			code, ok := envNumber(a)
			if !ok {
				return "", false
			}
			text = append(text, rune(code))
		}
		return string(text), true
	case path == "atob" || strings.HasSuffix(path, "Buffer.from"):
		if len(args) == 0 || args[0].Rest {
			return "", false
		}
		if bytes, ok := envBytes(args[0].Value); ok {
			return bytes, true
		}
		encoding := "base64"
		if path != "atob" {
			encoding = "utf8"
			if len(args) > 1 {
				encoding = strings.ToLower(arg(1))
			}
		}
		return envDecoded(arg(0), encoding)
	}
	d, ok := envUnwrap(n.X).(*js.DotExpr)
	if !ok {
		return "", false
	}
	method, _ := envName(d.Y)
	switch string(method) {
	case "toString", "valueOf", "trim", "normalize", "toWellFormed":
		return c.pathText(d.X, raw, parts, depth+1), true
	case "toLowerCase", "toLocaleLowerCase":
		return strings.ToLower(c.pathText(d.X, raw, parts, depth+1)), true
	case "toUpperCase", "toLocaleUpperCase":
		return strings.ToUpper(c.pathText(d.X, raw, parts, depth+1)), true
	case "decode":
		if len(args) > 0 && !args[0].Rest {
			if bytes, ok := envBytes(args[0].Value); ok {
				return bytes, true
			}
		}
		return arg(0), true
	case "replace", "replaceAll":
		from, to, text := arg(0), arg(1), c.pathText(d.X, raw, parts, depth+1)
		if strings.Contains(from+to+text, envGap) {
			return envGap + text + envGap, true
		}
		if string(method) == "replace" {
			return strings.Replace(text, from, to, 1), true
		}
		return strings.ReplaceAll(text, from, to), true
	case "slice", "substring", "substr":
		text := []rune(c.pathText(d.X, raw, parts, depth+1))
		cut, ok := envCut(string(method), len(text), args)
		if !ok || slices.Contains(text, rune(envGap[0])) {
			return envGap + string(text) + envGap, true
		}
		return string(text[cut[0]:cut[1]]), true
	case "concat":
		return c.pathText(d.X, raw, parts, depth+1) + joined(values(), ""), true
	case "join", "resolve":
		if list, ok := envUnwrap(d.X).(*js.ArrayExpr); ok && string(method) == "join" {
			sep := ","
			if len(args) > 0 {
				sep = arg(0)
			}
			elements := make([]js.IExpr, len(list.List))
			for i, element := range list.List {
				if !element.Spread {
					elements[i] = element.Value
				}
			}
			return joined(elements, sep), true
		}
		if pieces, ok := c.splitText(d.X, raw, parts, depth+1); ok && string(method) == "join" {
			sep := ","
			if len(args) > 0 {
				sep = arg(0)
			}
			return strings.Join(pieces, sep), true
		}
		return envGap + "/" + joined(values(), "/"), true
	}
	// Any other method of a text that the scan reads may make any text of
	// it: a gap on each side keeps a proc path under review.
	if text := c.pathText(d.X, raw, parts, depth+1); text != envGap {
		return envGap + text + envGap, true
	}
	return "", false
}

// splitText returns the pieces of a split of a text that the scan reads, or
// of [...text] and Array.from(text), each reversed as often as it is.
func (c *envLoadCheck) splitText(e js.IExpr, raw bool, parts map[js.INode]bool, depth int) ([]string, bool) {
	if depth > 32 {
		return nil, false
	}
	switch n := envUnwrap(e).(type) {
	case *js.ArrayExpr:
		if len(n.List) == 1 && n.List[0].Spread {
			return c.splitText(&js.CallExpr{X: &js.DotExpr{X: n.List[0].Value, Y: js.LiteralExpr{TokenType: js.IdentifierToken, Data: []byte("split")}}, Args: js.Args{List: []js.Arg{{Value: &js.LiteralExpr{TokenType: js.StringToken, Data: []byte(`""`)}}}}}, raw, parts, depth+1)
		}
	case *js.CallExpr:
		if envPath(envUnwrap(n.X)) == "Array.from" && len(n.Args.List) == 1 && !n.Args.List[0].Rest {
			text := c.pathText(n.Args.List[0].Value, raw, parts, depth+1)
			return strings.Split(text, ""), !strings.Contains(text, envGap)
		}
		d, ok := envUnwrap(n.X).(*js.DotExpr)
		if !ok {
			return nil, false
		}
		switch method, _ := envName(d.Y); string(method) {
		case "split":
			text, sep := c.pathText(d.X, raw, parts, depth+1), ""
			if len(n.Args.List) > 0 && !n.Args.List[0].Rest {
				sep = c.pathText(n.Args.List[0].Value, raw, parts, depth+1)
			}
			return strings.Split(text, sep), !strings.Contains(text+sep, envGap)
		case "reverse", "toReversed":
			pieces, ok := c.splitText(d.X, raw, parts, depth+1)
			slices.Reverse(pieces)
			return pieces, ok
		}
	}
	return nil, false
}

// envNumber returns the value of an argument that is a number literal.
func envNumber(a js.Arg) (uint64, bool) {
	literal, ok := envUnwrap(a.Value).(*js.LiteralExpr)
	if !ok || a.Rest || literal.TokenType != js.DecimalToken && literal.TokenType != js.IntegerToken && literal.TokenType != js.HexadecimalToken && literal.TokenType != js.OctalToken && literal.TokenType != js.BinaryToken {
		return 0, false
	}
	code, err := strconv.ParseUint(strings.ReplaceAll(string(literal.Data), "_", ""), 0, 32)
	return code, err == nil
}

// envBytes returns the text of an array of byte literals, bare, in a typed
// array, or in a from of one.
func envBytes(e js.IExpr) (string, bool) {
	switch n := envUnwrap(e).(type) {
	case *js.NewExpr:
		if n.Args != nil && len(n.Args.List) == 1 && strings.HasSuffix(envPath(envUnwrap(n.X)), "Array") {
			return envBytes(n.Args.List[0].Value)
		}
	case *js.CallExpr:
		if path := envPath(envUnwrap(n.X)); (strings.HasSuffix(path, "Array.from") || strings.HasSuffix(path, "Array.of")) && len(n.Args.List) > 0 {
			if strings.HasSuffix(path, "Array.of") {
				return envBytes(&js.ArrayExpr{List: func() []js.Element {
					list := make([]js.Element, len(n.Args.List))
					for i, a := range n.Args.List {
						list[i] = js.Element{Value: a.Value, Spread: a.Rest}
					}
					return list
				}()})
			}
			return envBytes(n.Args.List[0].Value)
		}
	case *js.ArrayExpr:
		var bytes []rune
		for _, element := range n.List {
			code, ok := envNumber(js.Arg{Value: element.Value, Rest: element.Spread})
			if !ok || element.Value == nil {
				return "", false
			}
			bytes = append(bytes, rune(code))
		}
		return string(bytes), true
	}
	return "", false
}

// envCut returns the start and end that slice, substring or substr takes
// from a text of size runes, with number arguments only.
func envCut(method string, size int, args []js.Arg) ([2]int, bool) {
	var at [2]int
	at[1] = size
	for i := range min(len(args), 2) {
		literal, ok := envUnwrap(args[i].Value).(*js.LiteralExpr)
		negative := false
		if unary, isUnary := envUnwrap(args[i].Value).(*js.UnaryExpr); isUnary && unary.Op == js.NegToken {
			literal, ok = envUnwrap(unary.X).(*js.LiteralExpr)
			negative = true
		}
		if !ok || args[i].Rest {
			return at, false
		}
		value, err := strconv.Atoi(string(literal.Data))
		if err != nil {
			return at, false
		}
		if negative {
			value = -value
		}
		at[i] = value
	}
	clamp := func(v int) int { return max(0, min(size, v)) }
	switch method {
	case "slice":
		for i := range at {
			if at[i] < 0 {
				at[i] += size
			}
		}
		at[0], at[1] = clamp(at[0]), clamp(at[1])
	case "substring":
		at[0], at[1] = clamp(at[0]), clamp(at[1])
		if at[0] > at[1] {
			at[0], at[1] = at[1], at[0]
		}
	case "substr":
		if at[0] < 0 {
			at[0] += size
		}
		at[0] = clamp(at[0])
		if len(args) > 1 {
			at[1] = clamp(at[0] + max(0, at[1]))
		} else {
			at[1] = size
		}
	}
	if at[1] < at[0] {
		at[1] = at[0]
	}
	return at, true
}

// envPathCalls are the calls whose value is the text of their first argument,
// its %-escapes decoded at most.
var envPathCalls = map[string]bool{"String": true, "decodeURI": true, "decodeURIComponent": true, "unescape": true, "fileURLToPath": true, "pathToFileURL": true, "normalize": true, "toNamespacedPath": true}

// envDecoded returns the text that atob or Buffer.from builds from text in
// an encoding: base64, hex, or text; not one with a gap.
func envDecoded(text, encoding string) (string, bool) {
	if strings.Contains(text+encoding, envGap) {
		return "", false
	}
	switch encoding {
	case "hex":
		decoded, err := hex.DecodeString(text[:len(text)&^1])
		return string(decoded), err == nil
	case "base64", "base64url":
		clean := strings.TrimRight(strings.NewReplacer("-", "+", "_", "/", "\n", "", " ", "").Replace(text), "=")
		decoded, err := base64.RawStdEncoding.DecodeString(clean)
		return string(decoded), err == nil
	}
	return text, true
}

// envQuasi returns the text of a template part, without its ` } or ${, and
// cooked: its escapes decoded.
func envQuasi(value []byte, cooked bool) string {
	text := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(string(value), "`"), "}"), "${")
	text = strings.TrimSuffix(text, "`")
	if cooked {
		return envCooked(text)
	}
	return text
}

// envCooked decodes the escapes of a JavaScript string: \x, \u, \u{},
// legacy octal, a line continuation and the one-letter ones.
func envCooked(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			b.WriteByte(text[i])
			continue
		}
		i++
		switch c := text[i]; {
		case c == 'x' || c == 'u':
			digits := map[byte]int{'x': 2, 'u': 4}[c]
			hexText := text[i+1 : min(len(text), i+1+digits)]
			if c == 'u' && strings.HasPrefix(text[i+1:], "{") {
				end := strings.IndexByte(text[i+1:], '}')
				if end < 0 {
					b.WriteByte(c)
					continue
				}
				hexText, digits = text[i+2:i+1+end], end+1
			}
			code, err := strconv.ParseUint(hexText, 16, 32)
			if err != nil {
				b.WriteByte(c)
				continue
			}
			b.WriteRune(rune(code))
			i += digits
		case c >= '0' && c <= '7':
			end := i + 1
			for end < len(text) && end < i+3 && text[end] >= '0' && text[end] <= '7' {
				end++
			}
			code, _ := strconv.ParseUint(text[i:end], 8, 32)
			b.WriteRune(rune(code))
			i = end - 1
		case c == '\r' || c == '\n':
			if c == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
		default:
			b.WriteString(map[byte]string{'n': "\n", 't': "\t", 'r': "\r", 'b': "\b", 'f': "\f", 'v': "\v"}[c])
			if !strings.ContainsRune("ntrbfv", rune(c)) {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// envPercentDecode decodes each %XX of text, as a file URL is read.
func envPercentDecode(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if code, err := strconv.ParseUint(text[i+1:min(len(text), i+3)], 16, 8); text[i] == '%' && i+2 < len(text) && err == nil {
			b.WriteByte(byte(code))
			i += 2
			continue
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// envEnvironText reports whether a path in text, cut at white space, quotes
// and the separators of a shell, may name a /proc/*/environ file once //, .
// and .. are folded: one with a part that is environ, or that a gap, which
// may hold a /, can make environ (env + a gap, a gap + iron); and one under
// proc or dev/fd whose last part the scan cannot read (a gap, a start of
// environ, .. or a folder).
func envEnvironText(text string) bool {
	for _, token := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n\v\f;|&<>()'\"`", r) }) {
		var list []string
		for _, part := range strings.Split(token, "/") {
			switch {
			case part == "." || part == "" && len(list) > 0:
			case part == ".." && len(list) > 0 && !strings.Contains(list[len(list)-1], envGap) && list[len(list)-1] != "..":
				list = list[:len(list)-1]
			default:
				list = append(list, part)
			}
		}
		if strings.HasSuffix(token, "/") || strings.HasSuffix(token, "/.") || len(list) == 0 {
			list = append(list, "")
		}
		proc := false
		for i, part := range list {
			if envMayBeEnviron(part) {
				return true
			}
			proc = proc || slices.Contains(strings.Split(part, envGap), "proc") || part == "fd" && i > 0 && list[i-1] == "dev"
		}
		if last := list[len(list)-1]; proc && (strings.Contains(last, envGap) || last == ".." || strings.HasPrefix("environ", last)) {
			return true
		}
	}
	return false
}

// envMayBeEnviron reports whether part is environ, or holds text and gaps
// that may make a part environ: a run of its pieces between gaps, open at an
// end that a gap ends, with three letters of environ or more, matches it.
// One or two letters and a gap are any text; under proc, envEnvironText
// holds a gap at the end on its own.
func envMayBeEnviron(part string) bool {
	if part == "environ" {
		return true
	}
	pieces := strings.Split(part, envGap)
	for i := range pieces {
		for j := i; j < len(pieces) && len(pieces) > 1; j++ {
			if len(strings.Join(pieces[i:j+1], "")) >= 3 && envPieces(pieces[i:j+1], i > 0, j < len(pieces)-1, "environ") {
				return true
			}
		}
	}
	return false
}

// envPieces reports whether text is pieces with any text between each two,
// and before the first or after the last where that end is open.
func envPieces(pieces []string, openStart, openEnd bool, text string) bool {
	if len(pieces) == 1 {
		switch {
		case openStart && openEnd:
			return strings.Contains(text, pieces[0])
		case openStart:
			return strings.HasSuffix(text, pieces[0])
		case openEnd:
			return strings.HasPrefix(text, pieces[0])
		}
		return text == pieces[0]
	}
	first, last := pieces[0], pieces[len(pieces)-1]
	if !openStart {
		if !strings.HasPrefix(text, first) {
			return false
		}
		text, first = text[len(first):], ""
	}
	if !openEnd {
		if !strings.HasSuffix(text, last) {
			return false
		}
		text, last = text[:len(text)-len(last)], ""
	}
	for _, piece := range append(append([]string{first}, pieces[1:len(pieces)-1]...), last) {
		at := strings.Index(text, piece)
		if at < 0 {
			return false
		}
		text = text[at+len(piece):]
	}
	return true
}

// envEnvCalls are the calls that take process.env and return a copy, its
// keys or a test of one, which the scan reads (keyRead) or which enumerate it.
var envEnvCalls = map[string]bool{
	"Object.keys": true, "Object.entries": true, "Object.values": true, "Object.freeze": true, "Object.seal": true, "Object.assign": true,
	"Object.getOwnPropertyNames": true, "Object.getOwnPropertyDescriptor": true, "Object.hasOwn": true, "structuredClone": true, "JSON.stringify": true,
	"Reflect.ownKeys": true, "Reflect.get": true, "Object.prototype.hasOwnProperty.call": true, "Reflect.has": true, "Reflect.getOwnPropertyDescriptor": true,
}

// flag checks a NODE_OPTIONS or execArgv key set to value (nil when the
// scan cannot see all of it): each option of a literal must pass
// envProgramAllowed for Node, and anything else is held, as is an envPairs
// key.
func (c *envLoadCheck) flag(key string, value js.IExpr, at js.INode) {
	var texts []string
	switch key {
	case "envPairs":
		c.hold("envPairs", at)
		return
	case "NODE_OPTIONS":
		if value != nil {
			c.a.loadTexts(value, 0, func(text string, whole bool) {
				if whole {
					texts = append(texts, strings.Fields(text)...)
				} else {
					value = nil
				}
			})
		}
		if value == nil || len(texts) == 0 && !envPlainValue(envUnwrap(value)) {
			c.hold("NODE_OPTIONS "+c.a.summary(value, 0), at)
		}
	case "execArgv":
		array, _ := envUnwrap(value).(*js.ArrayExpr)
		for i := 0; array != nil && i < len(array.List); i++ {
			text, ok := envLiteralString(array.List[i].Value)
			if !ok || array.List[i].Spread {
				array = nil
				break
			}
			texts = append(texts, text)
		}
		if array == nil {
			c.hold("execArgv "+c.a.summary(value, 0), at)
		}
	}
	for _, text := range texts {
		if !envProgramAllowed(text, true, false, true) && c.refused == "" {
			c.refused = fmt.Sprintf("%s(%q)", key, text)
		}
	}
}

// hold makes key a dynamic entry that the reconcile never classes.
func (c *envLoadCheck) hold(key string, at js.INode) {
	c.sites = append(c.sites, envSite{key, c.at(at)})
}

// take records what judge made of a load target: false, with the load
// refused, when it refuses the target; a held target is a dynamic entry.
func (c *envLoadCheck) take(name, text string, arg js.IExpr, hold string, ok bool) bool {
	if !ok {
		c.refused = fmt.Sprintf("%s(%q)", cmp.Or(name, "import"), text)
	} else if hold != "" {
		c.sites = append(c.sites, envSite{"load " + strconv.Quote(hold), c.at(arg)})
	}
	return ok
}

// judge returns what a load of kind (envLoader) does with a target text:
// "" and true takes it, a text and true holds it for review, and false
// refuses it. A module is a node: or built-in name, a file in the bundle
// with a script extension (envLoadExts), or a package of another name, held
// unless the lockfile installs it (renderEnvInventory); a package import (#)
// or the package's own name, which the package.json the bundle does not hold
// maps, is refused. A file outside the bundle is held when a page or
// osascript runs the call (envPageCalls), or when it is a node_modules folder
// above the bundle that the lockfile fills, and refused otherwise. fork,
// Worker and dlopen take a path from the working directory unless it is
// built from __dirname or import.meta.url (file ""). A program and its
// arguments go by envProgramAllowed.
func (c *envLoadCheck) judge(text string, whole bool, kind byte, target, node bool, file string) (string, bool) {
	return envJudge(text, whole, kind, target, node, file, c.pages > 0)
}

// envJudge is judge for a call that a page runs (page) or not.
func envJudge(text string, whole bool, kind byte, target, node bool, file string, page bool) (string, bool) {
	switch {
	case kind == 'p':
		return "", envProgramAllowed(text, whole, target, node)
	case !whole:
		return "", envLoadAllowed(text, false, kind, target)
	case kind == 'm' && strings.HasPrefix(text, "node:"):
		return "", true
	}
	switch envLoadPlace(file, text) {
	case "in":
		return "", envLoadAllowed(text, false, kind, target)
	case "node_modules":
		return text, true
	case "bare":
		switch {
		case kind != 'm' || strings.HasPrefix(text, "#") || envPackage(text) == "@google/gemini-cli":
		case envBuiltins[text]:
			return "", true
		default:
			return text, true
		}
	case "out":
		if page {
			return text, true
		}
	}
	return "", false
}

// judgeHead returns what a load does with the start of a target that the
// check cannot fold whole (loadHead): a file start outside the bundle goes as
// judge has it, and a bare start says nothing of where the load is. A start
// that ends in .. may go on with a /, so it is placed as a folder.
func (c *envLoadCheck) judgeHead(head, file string) (string, bool) {
	next := "x"
	if head[strings.LastIndex(head, "/")+1:] == ".." {
		next = "/x"
	}
	switch envLoadPlace(file, head+next) {
	case "node_modules":
		return head + "...", true
	case "out":
		if c.pages > 0 {
			return head + "...", true
		}
		return "", false
	}
	return "", true
}

// envSchemeRE matches a text that starts with a URL scheme, such as file: or
// data:.
var envSchemeRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// envLoadPlace returns where a load target of a file of the bundle (file,
// or "" for the working directory) is: bare for a module name, in for a
// path in the bundle, node_modules for a node_modules folder above it, and
// out for any other path, a URL or a \. A module name with a .. part
// is out: Node joins it to a node_modules folder as a path.
func envLoadPlace(file, text string) string {
	switch {
	case strings.Contains(text, `\`) || envSchemeRE.MatchString(text) || strings.HasPrefix(text, "/"):
		return "out"
	case text != "." && text != ".." && !strings.HasPrefix(text, "./") && !strings.HasPrefix(text, "../"):
		if slices.ContainsFunc(strings.Split(text, "/"), func(part string) bool { return part == ".." }) {
			return "out"
		}
		return "bare"
	case file == "":
		return "out"
	}
	joined := path.Join(path.Dir(file), text)
	if joined != ".." && !strings.HasPrefix(joined, "../") {
		return "in"
	}
	up := 0
	for ; strings.HasPrefix(joined, "../"); up++ {
		joined = joined[3:]
	}
	if up <= 4 && strings.HasPrefix(joined, "node_modules/") {
		return "node_modules"
	}
	return "out"
}

// envPackage returns the package of a module name: its first segment, or
// its first two for a scoped name.
func envPackage(name string) string {
	parts := strings.SplitN(name, "/", 3)
	if strings.HasPrefix(name, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// envBuiltins are the names of Node's built-in modules that a load may take
// without node: (require("module").builtinModules).
var envBuiltins = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`_http_agent _http_client _http_common _http_incoming
		_http_outgoing _http_server _stream_duplex _stream_passthrough _stream_readable
		_stream_transform _stream_wrap _stream_writable _tls_common _tls_wrap assert
		assert/strict async_hooks buffer child_process cluster console constants crypto
		dgram diagnostics_channel dns dns/promises domain events fs fs/promises http http2
		https inspector inspector/promises module net os path path/posix path/win32
		perf_hooks process punycode querystring readline readline/promises repl stream
		stream/consumers stream/promises stream/web string_decoder sys timers
		timers/promises tls trace_events tty url util util/types v8 vm wasi worker_threads
		zlib`) {
		envBuiltins[name] = true
	}
}

// envNodeFlags are Node's options that load code or an env file, or open a
// debugger port through which any local process runs code; envProgramAllowed
// refuses them, with their = form for any program.
var envNodeFlags = []string{"-r", "--require", "--import", "--loader", "--experimental-loader", "--env-file", "--env-file-if-exists", "--experimental-config-file", "--experimental-default-config-file", "-e", "--eval", "-p", "--print", "--inspect", "--inspect-brk", "--inspect-wait", "--inspect-port", "--debug-port", "--debug", "--debug-brk"}

// envScriptExts are the extensions of a file that Node runs as a script.
var envScriptExts = []string{".js", ".mjs", ".cjs", ".node", ".ts", ".mts", ".cts"}

// envProgramAllowed reports whether spawn or execFile may take text as its
// program (target) or an argument: a program by a bare name, not a path, and
// no argument that names a script (envScriptExts), hands Node code to load
// (envNodeFlags) or, for Node (node), is not an option, as the first such is
// the script that Node runs. Other arguments go by envLoadAllowed.
func envProgramAllowed(text string, whole, target, node bool) bool {
	flag, _, _ := strings.Cut(text, "=")
	switch {
	case target && whole:
		return !strings.ContainsAny(text, `/\:`) && !strings.HasPrefix(text, ".")
	case target:
		return envLoadAllowed(text, false, 'p', true)
	case slices.Contains(envNodeFlags, flag) && strings.HasPrefix(flag, "--") && strings.Contains(text, "="):
		return false
	case whole && slices.Contains(envScriptExts, strings.ToLower(filepath.Ext(text))):
		return false
	case node && whole && (slices.Contains(envNodeFlags, text) || !strings.HasPrefix(text, "-")):
		return false
	}
	return envLoadAllowed(text, whole, 'p', false)
}

// envFunc returns n when it is a function or an arrow function, or nil.
func envFunc(n js.INode) any {
	switch n := n.(type) {
	case *js.ArrowFunc:
		return n
	case *js.FuncDecl:
		return n
	}
	return nil
}

// envPageCalls are the calls whose function argument a browser page runs
// (puppeteer's evaluate) or osascript runs (runJxa), not Node.
var envPageCalls = map[string]bool{"evaluate": true, "evaluateHandle": true, "evaluateOnNewDocument": true, "$eval": true, "$$eval": true, "runJxa": true}

// envFileRelative reports whether a fork or Worker path is the file's own,
// through import.meta.url or __dirname; a plain path is the working
// directory's, which the agent writes.
func envFileRelative(e js.IExpr) bool {
	found := false
	js.Walk(envFirst(func(n js.INode) bool {
		if v, ok := n.(*js.Var); ok && envDirname(v) {
			found = true
		} else if d, ok := n.(*js.DotExpr); ok && envImportMeta(d.X) {
			found = true
		}
		return !found
	}), e)
	return found
}

// envImportMeta reports whether e is import.meta.
func envImportMeta(e js.IExpr) bool {
	switch e.(type) {
	case *js.ImportMetaExpr:
		return true
	}
	return false
}

// envDirname reports whether v is __dirname, as esbuild names it.
func envDirname(v *js.Var) bool {
	return strings.TrimRight(string(v.Data), "0123456789") == "__dirname"
}

// node reports whether a program runs Node: node or nodejs by name, or
// process.execPath, argv0 or argv[0].
func (c *envLoadCheck) node(e js.IExpr) bool {
	program := envPath(envUnwrap(e))
	if x, y := envMember(envUnwrap(e)); x != nil && c.key(y) == "0" {
		program = envPath(x)
	}
	node := strings.HasSuffix(program, "execPath") || strings.HasSuffix(program, "argv0") || strings.HasSuffix(program, "argv")
	c.a.loadTexts(e, 0, func(text string, _ bool) {
		node = node || slices.Contains([]string{"node", "nodejs"}, path.Base(text))
	})
	return node
}

// envLoaderKind returns 2 for createRequire and 1 for require by a name: that
// alone for a variable (exact), else any name that ends in it, in any case,
// with _, $ or digits off. A name with $$ (rollup's require$$0) is a module.
func envLoaderKind(name string, exact bool) byte {
	t := strings.Trim(name, "_$0123456789")
	switch {
	case strings.Contains(name, "$$"):
	case strings.EqualFold(t, "createRequire"):
		return 2
	case t == "require" || !exact && len(t) >= 7 && strings.EqualFold(t[len(t)-7:], "require"):
		return 1
	}
	return 0
}

// envRequireShim is esbuild's __require as the parser prints it; its require
// reaches only __require, whose calls the check reads.
const envRequireShim = `(((Params(Binding(x)) => Stmt({ Stmt(return (((typeof require)!=="undefined") ? require : (((typeof Proxy)!=="undefined") ? (new Proxy(x, {get: (Params(Binding(a), Binding(b)) => Stmt({ Stmt(return (((((typeof require)!=="undefined") ? require : a))[b])) }))})) : x))) })))(Decl(function Params(Binding(x)) Stmt({ Stmt(if ((typeof require)!=="undefined") Stmt(return ((require.apply)(this, arguments)))) Stmt(throw (Error((('Dynamic require of "'+x)+'" is not supported')))) }))))`

func (c *envLoadCheck) shim(n js.INode) bool {
	if b, ok := n.(*js.BindingElement); ok && b.Default != nil {
		v, ok := b.Binding.(*js.Var)
		return ok && envLoaderKind(string(v.Data), true) == 1 && b.Default.String() == envRequireShim
	}
	return false
}

// strong returns what e is: a loader kind, or 4 for a holder of require. A
// variable is by its name (module and the globals hold), import or aliases; a
// member by its key, of a holder for require (a prototype or main holds); and
// a call of createRequire, a loader's bind or Reflect.get of a loader key.
func (c *envLoadCheck) strong(e js.IExpr) byte {
	switch n := e.(type) {
	case *js.Var:
		holder := slices.Contains([]string{"module", "globalThis", "global", "window", "self"}, string(n.Data))
		return c.aliases[envRoot(n)] | c.named[string(n.Data)] | envLoaderKind(string(n.Data), true) | map[bool]byte{true: 4}[holder]
	case *js.DotExpr, *js.IndexExpr:
		x, y := envMember(n)
		if key := c.key(y); envLoaderKind(key, false) == 2 || envLoaderKind(key, false) == 1 && c.flows(x)&4 != 0 {
			return envLoaderKind(key, false)
		} else if key == "prototype" || key == "mainModule" || key == "main" {
			return 4
		}
	case *js.CallExpr:
		if x, y := envMember(envUnwrap(n.X)); x != nil && c.key(y) == "bind" {
			return c.flows(x) & 1
		} else if envPath(n.X) == "Reflect.get" {
			return envLoaderKind(c.text(envArg(n, 1)), false)
		}
		return c.flows(n.X) & 2 >> 1
	}
	return 0
}

// flows returns what e may be (strong) through groups, sequences, branches,
// ||, ??, the right of &&, await and assignments.
func (c *envLoadCheck) flows(e js.IExpr) byte {
	switch n := envUnwrap(e).(type) {
	case *js.CondExpr:
		return c.flows(n.X) | c.flows(n.Y)
	case *js.UnaryExpr:
		if n.Op == js.AwaitToken {
			return c.flows(n.X)
		}
	case *js.BinaryExpr:
		if n.Op == js.OrToken || n.Op == js.NullishToken {
			return c.flows(n.X) | c.flows(n.Y)
		} else if n.Op == js.AndToken || envAssign(n.Op) {
			return c.flows(n.Y)
		}
	}
	return c.strong(envUnwrap(e))
}

// envAssign reports whether op assigns its right side: =, ||=, ??= or &&=.
func envAssign(op js.TokenType) bool {
	return op == js.EqToken || op == js.OrEqToken || op == js.NullishEqToken || op == js.AndEqToken
}

// envAlias binds a variable to an expression, or to the kind of a key.
type envAlias struct {
	to   *js.Var
	from js.IExpr
	kind byte
}

// envAliasWalk finds the imports, bindings, assignments and pattern keys of
// the variables before the check reads their uses; bind then gives each what
// it may be, through chains.
type envAliasWalk struct{ c *envLoadCheck }

func (w envAliasWalk) Enter(n js.INode) js.IVisitor {
	switch n := n.(type) {
	case *js.ImportStmt:
		node := envNodeModule(strings.Trim(string(n.Module), "\"'"))
		if node && n.Default != nil {
			w.c.modules[string(n.Default)] = true
		}
		if run := strings.TrimPrefix(strings.Trim(string(n.Module), "\"'`"), "node:"); envRunModules[run] {
			if n.Default != nil {
				w.c.imports[string(n.Default)] = run
			}
			for _, alias := range n.List {
				if name := cmp.Or(string(alias.Name), string(alias.Binding)); name == "*" || name == "default" {
					w.c.imports[string(alias.Binding)] = run
				} else {
					w.c.imports[string(alias.Binding)] = run + "." + name
				}
			}
		}
		for _, alias := range n.List {
			w.c.named[string(alias.Binding)] |= envLoaderKind(cmp.Or(string(alias.Name), string(alias.Binding)), true)
			if node && (string(alias.Name) == "*" || string(alias.Name) == "default") {
				w.c.modules[string(alias.Binding)] = true
			}
		}
	case *js.BindingElement:
		if n.Default != nil {
			w.c.bindRun(n.Binding, n.Default)
		}
		if v, ok := n.Binding.(*js.Var); ok && n.Default != nil {
			w.c.edges = append(w.c.edges, envAlias{v, n.Default, 0})
			w.c.modules[string(v.Data)] = w.c.modules[string(v.Data)] || w.c.nodeModule(n.Default)
		}
	case *js.BindingObjectItem:
		if v, ok := n.Value.Binding.(*js.Var); ok && n.Key != nil {
			w.c.edges = append(w.c.edges, envAlias{v, nil, envLoaderKind(w.c.key(w.c.propertyKey(n.Key)), false)})
		}
	case *js.BinaryExpr:
		if v, ok := n.X.(*js.Var); ok && envAssign(n.Op) {
			w.c.modules[string(v.Data)] = w.c.modules[string(v.Data)] || w.c.nodeModule(n.Y)
		}
		if envAssign(n.Op) {
			w.c.pattern(n.X, n.Y, 0)
			w.c.bindRun(envUnwrap(n.X), n.Y)
		}
	case *js.ForOfStmt:
		w.c.pattern(n.Init, nil, 0)
	}
	return w
}

func (envAliasWalk) Exit(js.INode) {}

// envHookNames are the keys of node:module that register hooks, which may
// resolve and load any later module from outside the bundle.
var envHookNames = map[string]bool{"register": true, "registerHooks": true}

// envNodeModule reports whether a module name is node:module.
func envNodeModule(name string) bool {
	return name == "module" || name == "node:module"
}

// hooks refuses a hook key of node:module (envHookNames): an import of it by
// name, a member of node:module under it, or a key of it in a pattern bound
// to node:module.
func (c *envLoadCheck) hooks(n js.INode) {
	var keys []string
	switch n := n.(type) {
	case *js.ImportStmt:
		for _, alias := range n.List {
			if envNodeModule(strings.Trim(string(n.Module), "\"'")) {
				keys = append(keys, cmp.Or(string(alias.Name), string(alias.Binding)))
			}
		}
	case *js.DotExpr, *js.IndexExpr:
		if x, y := envMember(n.(js.IExpr)); c.nodeModule(x) {
			keys = append(keys, c.key(y))
		}
	case *js.BindingElement:
		if pattern, ok := n.Binding.(*js.BindingObject); ok && n.Default != nil && c.nodeModule(n.Default) {
			for _, item := range pattern.List {
				keys = append(keys, c.key(c.propertyKey(item.Key)))
			}
		}
	case *js.BinaryExpr:
		if pattern, ok := envUnwrap(n.X).(*js.ObjectExpr); ok && envAssign(n.Op) && c.nodeModule(n.Y) {
			for _, item := range pattern.List {
				keys = append(keys, c.key(c.propertyKey(item.Name)))
			}
		}
	}
	for _, key := range keys {
		if envHookNames[key] {
			c.refused = fmt.Sprintf("module.%s", key)
			return
		}
	}
}

// nodeModule reports whether e is node:module: a name bound to it, an
// import or a require of it, or the constructor of module, through await and
// what flows does not read.
func (c *envLoadCheck) nodeModule(e js.IExpr) bool {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return c.modules[string(n.Data)]
	case *js.UnaryExpr:
		return n.Op == js.AwaitToken && c.nodeModule(n.X)
	case *js.DotExpr:
		x, ok := envUnwrap(n.X).(*js.Var)
		return ok && string(x.Data) == "module" && c.key(n.Y) == "constructor"
	case *js.CallExpr:
		x, ok := n.X.(*js.LiteralExpr)
		node := false
		if ok && x.TokenType == js.ImportToken || c.flows(n.X)&1 != 0 {
			c.a.loadTexts(envArg(n, 0), 0, func(text string, _ bool) { node = node || envNodeModule(text) })
		}
		return node
	}
	return false
}

// pattern binds the target of an assignment, or each key of a pattern.
func (c *envLoadCheck) pattern(x, from js.IExpr, kind byte) {
	if set, ok := x.(*js.BinaryExpr); ok && set.Op == js.EqToken {
		x = set.X // a default
	}
	switch x := x.(type) {
	case *js.Var:
		c.edges = append(c.edges, envAlias{x, from, kind})
	case *js.ObjectExpr:
		for _, p := range x.List {
			c.pattern(p.Value, nil, envLoaderKind(c.key(c.propertyKey(p.Name)), false))
		}
	}
}

func (c *envLoadCheck) bind() {
	for changed := true; changed; {
		changed = false
		for _, edge := range c.edges {
			if v, kind := envRoot(edge.to), edge.kind|c.flows(edge.from); c.aliases[v]|kind != c.aliases[v] {
				c.aliases[v] |= kind
				changed = true
			}
		}
	}
}

// envValues returns the values of args.
func envValues(args []js.Arg) (values []js.IExpr) {
	for _, arg := range args {
		values = append(values, arg.Value)
	}
	return values
}

// form returns the arguments that a call loads when it calls a loader (flows),
// its call, apply or bind, or Reflect.apply of it.
func (c *envLoadCheck) form(n *js.CallExpr) ([]js.IExpr, bool) {
	args, method := envValues(n.Args.List), ""
	if x, y := envMember(envUnwrap(n.X)); c.flows(envArg(n, 0))&1 != 0 && envPath(n.X) == "Reflect.apply" {
		args, method = args[1:], "apply"
	} else if method = c.key(y); x == nil || c.flows(x)&1 == 0 || !slices.Contains([]string{"call", "apply", "bind"}, method) {
		return args, c.flows(n.X)&1 != 0
	}
	if args = args[min(1, len(args)):]; method == "apply" {
		array, _ := envUnwrap(append(args, nil)[0]).(*js.ArrayExpr)
		for args = nil; array != nil && len(args) < len(array.List); {
			args = append(args, array.List[len(args)].Value)
		}
	}
	return args, true
}

// escape refuses a loader or createRequire (flows) where the check cannot read
// its calls: an argument (but the first of Reflect.apply), an element, a
// return, a yield, a base class, a key, member or export of another kind, and
// a descriptor of a loader key.
func (c *envLoadCheck) escape(n js.INode) {
	var out []js.IExpr
	keyed := map[string]js.IExpr{}
	switch n := n.(type) {
	case *js.CallExpr:
		out = envValues(n.Args.List)
		if path := envPath(n.X); path == "Reflect.apply" {
			out = out[min(1, len(out)):]
		} else if slices.Contains([]string{"Object.getOwnPropertyDescriptor", "Reflect.getOwnPropertyDescriptor"}, path) && envLoaderKind(c.text(envArg(n, 1)), false) != 0 {
			c.refused = "a loader used as a value (getOwnPropertyDescriptor)"
		}
	case *js.NewExpr:
		if n.Args != nil {
			out = envValues(n.Args.List)
		}
	case *js.ArrayExpr:
		for _, element := range n.List {
			out = append(out, element.Value)
		}
	case *js.ReturnStmt:
		out = append(out, n.Value)
	case *js.YieldExpr:
		out = append(out, n.X)
	case *js.ClassDecl:
		out = append(out, n.Extends)
	case *js.Property:
		keyed[c.key(c.propertyKey(n.Name))] = n.Value
	case *js.Field:
		keyed[c.key(c.propertyKey(&n.Name.PropertyName))] = n.Init
	case *js.BinaryExpr:
		if _, y := envMember(n.X); y != nil && envAssign(n.Op) {
			keyed[c.key(y)] = n.Y
		}
	case *js.ExportStmt:
		if decl, ok := n.Decl.(*js.VarDecl); ok {
			for _, b := range decl.List {
				if v, ok := b.Binding.(*js.Var); ok {
					keyed[string(v.Data)] = v
				}
			}
		} else if value, ok := n.Decl.(js.IExpr); ok && n.Default {
			out = append(out, value)
		}
		for _, alias := range n.List {
			local := &js.Var{Data: []byte(cmp.Or(string(alias.Name), string(alias.Binding)))}
			for v := range c.aliases {
				local = map[bool]*js.Var{true: v, false: local}[string(v.Data) == string(local.Data)]
			}
			keyed[string(alias.Binding)] = local
		}
	}
	for key, value := range keyed {
		if kind := c.flows(value) & 3; envLoaderKind(key, false)&kind != kind {
			out = append(out, value)
		}
	}
	for _, e := range out {
		if e != nil && c.refused == "" && c.flows(e)&3 != 0 {
			c.refused = "a loader used as a value (" + c.a.summary(e, 0) + ")"
		}
	}
}

// envObjectName reports whether name, trailing digits or _ off, ends in
// one of envObjectSuffixes in any case, as envObjectKey reads a key.
func envObjectName(name string) bool {
	if strings.Contains(name, `\u`) || strings.Contains(name, `\x`) {
		return true // an escape that envUnescape cannot read
	}
	name = strings.ToLower(strings.TrimRight(name, "0123456789_"))
	return slices.ContainsFunc(envObjectSuffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}

// key returns the name of a property or member key k, the text that a
// computed one folds to (loadTexts), or "".
func (c *envLoadCheck) key(k js.IExpr) string {
	if y, ok := envName(k); ok && (len(y) == 0 || y[0] != '"' && y[0] != '\'' && y[0] != '`') {
		return string(y)
	} else if v, ok := k.(*js.Var); ok { // #p
		return string(v.Data)
	}
	return c.text(k)
}

// text returns the whole text that k folds to (loadTexts), one that
// envObjectName takes if there are several, or "".
func (c *envLoadCheck) text(k js.IExpr) string {
	name := ""
	c.a.loadTexts(k, 0, func(text string, whole bool) {
		if text = envUnescape(text); whole && (name == "" || envObjectName(text)) {
			name = text
		}
	})
	return name
}

// at returns the offset of the first literal or name of n, or -1. Each use
// of a variable shares the text of its first, so a name is placed as the next
// identifier of its name after the last literal that the walk passed (pass).
func (c *envLoadCheck) at(n js.INode) int {
	at := -1
	js.Walk(envFirst(func(n js.INode) bool {
		switch n := n.(type) {
		case *js.LiteralExpr:
			at = c.a.offset(n.Data)
		case *js.Var:
			at = c.place(string(n.Data))
		}
		return at < 0
	}), n)
	return at
}

// pass notes each literal and name that the walk passes, for place.
func (c *envLoadCheck) pass(n js.INode) {
	switch n := n.(type) {
	case *js.LiteralExpr:
		c.anchorAt(c.a.offset(n.Data), len(n.Data))
	case *js.Var:
		c.seen[string(n.Data)]++
	case *js.ImportStmt, *js.ExportStmt: // the names of an import or export are no variables
		module := map[bool][]byte{true: nil}[false]
		if i, ok := n.(*js.ImportStmt); ok {
			module = i.Module
		} else if e := n.(*js.ExportStmt); e.Module != nil {
			module = e.Module
		}
		c.anchorAt(c.a.offset(module), len(module))
	}
}

// anchorAt starts place over after a literal of size bytes at at.
func (c *envLoadCheck) anchorAt(at, size int) {
	if at >= c.anchor {
		c.anchor, c.scanned = at+size, at+size
		clear(c.seen)
		clear(c.found)
	}
}

// envPlaceReach bounds how far past a literal place reads.
const envPlaceReach = 1 << 14

// place returns the offset of the identifier name that the walk reaches next:
// the one after the names of it that it passed since the last literal, or
// that literal's end when the text within envPlaceReach holds no more. It
// reads each byte after a literal once.
func (c *envLoadCheck) place(name string) int {
	end := min(len(c.a.buf), c.anchor+envPlaceReach)
	for len(c.found[name]) <= c.seen[name] && c.scanned < end {
		start := c.scanned
		for c.scanned < end && (isEnvIdentByte(c.a.buf[c.scanned]) || c.a.buf[c.scanned] >= 0x80) {
			c.scanned++
		}
		if c.scanned == start {
			c.scanned++
		} else if start == 0 || c.a.buf[start-1] != '.' {
			c.found[string(c.a.buf[start:c.scanned])] = append(c.found[string(c.a.buf[start:c.scanned])], start)
		}
		shellScanned.Add(uint64(c.scanned - start))
	}
	if found := c.found[name]; len(found) > c.seen[name] {
		return found[c.seen[name]]
	}
	return min(c.anchor, len(c.a.buf)-1)
}

// run holds each use of a module of envRunModules, or of a member of one, by
// a name that runs bound (runModule), a member of process.mainModule, require
// or module that Node resolves loads by (envModulePaths), and a key that
// loads a native SQLite extension.
func (c *envLoadCheck) run(n js.INode) {
	switch n := n.(type) {
	case *js.Var:
		if run := c.ran(n); run != "" {
			c.hold("run "+run, n)
		}
	case *js.DotExpr, *js.IndexExpr:
		x, _ := envMember(n.(js.IExpr))
		key := c.memberKey(n.(js.IExpr))
		if module := c.runModule(x); module != "" && key != "default" {
			c.hold("run "+module+"."+cmp.Or(key, "[...]"), n)
		}
		if this, ok := envUnwrap(x).(*js.LiteralExpr); ok && this.TokenType == js.ThisToken { // a field of the object's own
		} else if envModulePaths[key] || key == "paths" && envModuleObjects[c.lastName(x)] {
			c.hold("run Module."+key, n)
		}
		if envExtensionKeys[key] {
			c.hold("run "+key, n)
		}
	case *js.Property:
		if n.Name != nil && envExtensionKeys[c.key(c.propertyKey(n.Name))] {
			key := c.key(c.propertyKey(n.Name))
			c.hold("run "+key, n)
		}
	}
}

// envModulePaths are the members of node:module by which Node resolves and
// compiles a load: one changed sends a later load anywhere.
var envModulePaths = map[string]bool{"globalPaths": true, "_initPaths": true, "_nodeModulePaths": true, "_resolveFilename": true, "_findPath": true, "_pathCache": true, "_extensions": true, "_resolveLookupPaths": true, "_load": true, "_compile": true, "_preloadModules": true}

// envExtensionKeys load a native SQLite extension (node:sqlite).
var envExtensionKeys = map[string]bool{"loadExtension": true, "allowExtension": true, "enableLoadExtension": true}

// envRunModules are the built-in modules that start a child, a worker, a
// cluster, a test run, Node's inspector, a REPL, WASI or a trace, run a
// string as code or load a native extension. Each load of one, and each use
// of what it binds, is held for review.
var envRunModules = map[string]bool{"child_process": true, "cluster": true, "inspector": true, "inspector/promises": true, "test": true, "sqlite": true, "repl": true, "wasi": true, "trace_events": true, "worker_threads": true, "vm": true, "v8": true}

// ran returns what the variable e is bound to run (runOf), or "".
func (c *envLoadCheck) ran(e js.IExpr) string {
	if v, ok := envUnwrap(e).(*js.Var); ok && envRoot(v).Decl == js.NoDecl {
		return c.imports[string(v.Data)]
	} else if ok {
		return c.runs[c.a.offset(envRoot(v).Data)]
	}
	return ""
}

// memberKey returns the key of a member: its name, or what a computed key
// folds to (text).
func (c *envLoadCheck) memberKey(e js.IExpr) string {
	switch n := e.(type) {
	case *js.DotExpr:
		return c.key(n.Y)
	case *js.IndexExpr:
		if path := envPath(envUnwrap(n.Y)); strings.HasPrefix(path, "Symbol.") {
			return path // a well-known symbol, a key like a name
		}
		return c.text(n.Y)
	}
	return ""
}

// runOf returns what e runs: a module of envRunModules (runModule), a member
// of one, or a member of process in envProcessRuns, as module.member; or "".
func (c *envLoadCheck) runOf(e js.IExpr) string {
	if module := c.runModule(e); module != "" {
		return module
	} else if run := c.ran(e); run != "" {
		return run
	}
	x, _ := envMember(envUnwrap(e))
	if key := c.memberKey(envUnwrap(e)); x != nil && c.runModule(x) != "" && key != "" {
		return c.runModule(x) + "." + key
	} else if x != nil && c.processOnly(x) && envProcessRuns[key] {
		return "process." + key
	}
	return ""
}

// runModule returns the module of envRunModules that e is: a name bound to
// one, a require or import() of one, its .default, or an interop wrapper or
// await around one; or "".
func (c *envLoadCheck) runModule(e js.IExpr) string {
	if module, ok := c.ranModules[e]; ok {
		return module
	}
	module := c.runModuleOf(e)
	if c.ranModules != nil {
		c.ranModules[e] = module
	}
	return module
}

// envModuleObjects name what Node keeps the paths of a module's loads on.
var envModuleObjects = map[string]bool{"module": true, "mainModule": true, "main": true}

// lastName is the name of a variable, or the key of a member, that e is.
func (c *envLoadCheck) lastName(e js.IExpr) string {
	if v, ok := envUnwrap(e).(*js.Var); ok {
		return string(v.Data)
	}
	return c.memberKey(envUnwrap(e))
}

// runModuleOf is runModule without the memo, which keeps a chain such as
// .default.default from being read again at each of its links.
func (c *envLoadCheck) runModuleOf(e js.IExpr) string {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		if run := c.ran(n); envRunModules[run] {
			return run
		}
	case *js.UnaryExpr:
		if n.Op == js.AwaitToken {
			return c.runModule(n.X)
		}
	case *js.DotExpr:
		if c.key(n.Y) == "default" {
			return c.runModule(n.X)
		}
	case *js.CallExpr:
		if envInterop[envCallee(n)] && len(n.Args.List) > 0 {
			return c.runModule(n.Args.List[0].Value)
		}
		module := ""
		if x, ok := n.X.(*js.LiteralExpr); ok && x.TokenType == js.ImportToken || c.flows(n.X)&1 != 0 || envLoader(envCallee(n)) == 'm' {
			c.a.loadTexts(envArg(n, 0), 0, func(text string, _ bool) {
				if text = strings.TrimPrefix(text, "node:"); envRunModules[text] {
					module = text
				}
			})
		}
		return module
	}
	return ""
}

// bindRun binds the variables that a binding or an assignment of what runs
// (runOf) gives: the whole of it, or a key that a pattern takes from a module
// or from process.
func (c *envLoadCheck) bindRun(x js.INode, from js.IExpr) {
	module, process := c.runModule(from), c.processOnly(from)
	bind := func(v any, key string) {
		if v, ok := v.(*js.Var); ok && (module != "" || process && envProcessRuns[key]) {
			c.runs[c.a.offset(envRoot(v).Data)] = cmp.Or(module, "process") + "." + key
		}
	}
	switch x := x.(type) {
	case *js.Var:
		if run := c.runOf(from); run != "" {
			c.runs[c.a.offset(envRoot(x).Data)] = run
		}
	case *js.BindingObject:
		for _, item := range x.List {
			if item.Key != nil {
				bind(item.Value.Binding, c.key(c.propertyKey(item.Key)))
			}
		}
	case *js.ObjectExpr:
		for _, property := range x.List {
			if property.Name != nil {
				bind(envUnwrap(property.Value), c.key(c.propertyKey(property.Name)))
			}
		}
	}
}

// envUnescape reads the escapes of a JavaScript string or name, and keeps a
// text with a \u or \x escape that it cannot read as it is.
func envUnescape(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			out.WriteByte(text[i])
			continue
		}
		hex, rest := "", text[i+1:]
		switch {
		case strings.HasPrefix(rest, "u{") && strings.IndexByte(rest, '}') > 2:
			hex = rest[2:strings.IndexByte(rest, '}')]
			i += len(hex) + 3
		case strings.HasPrefix(rest, "u") && len(rest) >= 5:
			hex, i = rest[1:5], i+5
		case strings.HasPrefix(rest, "x") && len(rest) >= 3:
			hex, i = rest[1:3], i+3
		case rest == "":
			return text
		default:
			out.WriteString(map[byte]string{'n': "\n", 't': "\t", 'r': "\r", 'b': "\b", 'f': "\f", 'v': "\v", '0': "\x00"}[rest[0]])
			if !strings.ContainsRune("ntrbfv0", rune(rest[0])) {
				out.WriteByte(rest[0])
			}
			i++
			continue
		}
		code, err := strconv.ParseUint(hex, 16, 21)
		if err != nil {
			return text
		}
		out.WriteRune(rune(code))
	}
	return out.String()
}

// envFirst is a visitor that walks while its function holds.
type envFirst func(js.INode) bool

func (f envFirst) Enter(n js.INode) js.IVisitor {
	if f(n) {
		return f
	}
	return nil
}

func (f envFirst) Exit(js.INode) {}

// object notes an env object that the text scan of the bundle cannot see: the
// value of a property, a class field, an assignment or a Reflect.set or
// defineProperty whose key envObjectName takes (name: value), a read of a
// member that it takes but env, which the text scan reads, and a key of a
// pattern that it takes ({name} pattern). A key may be computed: one that
// folds to such a name counts, so a site that spells env in pieces is new.
func (c *envLoadCheck) object(n js.INode) {
	add := func(key string, at js.INode, value js.IExpr) {
		if value != nil {
			for {
				if set, ok := envUnwrap(value).(*js.BinaryExpr); ok && set.Op == js.EqToken {
					value = set.Y
					continue
				}
				break
			}
			if !envObjectValue(envUnwrap(value)) {
				return
			}
			key += ": " + c.a.summary(value, 0)
		}
		c.sites = append(c.sites, envSite{key, c.at(at)})
	}
	switch n := n.(type) {
	case *js.NewExpr:
		c.callees[envUnwrap(n.X)] = true
	case *js.CallExpr:
		c.callees[envUnwrap(n.X)] = true
		path := envPath(envUnwrap(n.X))
		for i := 1; i+1 < len(n.Args.List); i++ {
			if name := c.text(n.Args.List[i].Value); envObjectName(name) {
				add(name, n.Args.List[i].Value, n.Args.List[i+1].Value)
			} else if i == 1 && name == "" && (path == "Reflect.set" || path == "Reflect.defineProperty") {
				add("[...] env?", n.X, n.Args.List[2].Value)
			}
		}
	case *js.Property:
		if n.Name != nil && envObjectName(c.key(c.propertyKey(n.Name))) {
			add(c.key(c.propertyKey(n.Name)), n, n.Value)
		}
	case *js.Field:
		name := ""
		if n.Name.Private != nil {
			name = string(n.Name.Private.Data)
		} else {
			name = c.key(c.propertyKey(&n.Name.PropertyName))
		}
		if envObjectName(name) && n.Init != nil {
			add(name, n.Init, n.Init)
		}
	case *js.BindingObjectItem:
		if name := c.key(c.propertyKey(n.Key)); n.Key != nil && envObjectName(name) && (name != "env" || n.Key.Computed != nil) {
			add("{"+name+"} pattern", n.Key, nil)
		}
	case *js.BinaryExpr:
		if member := c.member(n.X); n.Op == js.EqToken && member != "" {
			c.callees[envUnwrap(n.X)] = true
			add(member, n.X, n.Y)
		}
	case *js.DotExpr, *js.IndexExpr:
		x, y := envMember(n.(js.IExpr))
		if name := c.member(n.(js.IExpr)); name != "" && !c.callees[n.(js.IExpr)] && !envProcessObject(x) {
			if _, dot := n.(*js.DotExpr); name != "env" || !dot && !envIsLiteral(y) {
				add(c.a.summary(n.(js.IExpr), 0), y, nil)
			}
		}
	}
}

// envObjectValue reports whether a value may be an env object: anything but
// void 0, a function or a class, so that an export of getEnv is no entry.
func envObjectValue(e js.IExpr) bool {
	switch n := e.(type) {
	case *js.FuncDecl, *js.ArrowFunc, *js.ClassDecl, *js.MethodDecl:
		return false
	case *js.Var:
		return n.Decl != js.FunctionDecl
	case *js.UnaryExpr:
		return n.Op != js.VoidToken
	}
	return true
}

// envIsLiteral reports whether e is a string literal.
func envIsLiteral(e js.IExpr) bool {
	_, ok := e.(*js.LiteralExpr)
	return ok
}

// propertyKey returns the key expression of a property name: its literal, or
// the computed expression.
func (c *envLoadCheck) propertyKey(name *js.PropertyName) js.IExpr {
	if name == nil {
		return nil
	} else if name.Computed != nil {
		return name.Computed
	}
	return &name.Literal
}

// envProcessObject reports whether x is a process or the env of one.
func envProcessObject(x js.IExpr) bool {
	_, y := envMember(envUnwrap(x))
	if name, _ := envName(y); string(name) == "env" {
		x, _ = envMember(envUnwrap(x))
	}
	switch n := envUnwrap(x).(type) {
	case *js.Var:
		return isEnvProcessName(string(n.Data))
	case *js.DotExpr:
		name, _ := envName(n.Y)
		return isEnvProcessName(string(name))
	}
	return false
}

// envMember returns the object and the key of a member.
func envMember(e js.IExpr) (js.IExpr, js.IExpr) {
	switch n := e.(type) {
	case *js.DotExpr:
		return n.X, n.Y
	case *js.IndexExpr:
		return n.X, n.Y
	}
	return nil, nil
}

// member returns the key of a member that envObjectName takes, or "".
func (c *envLoadCheck) member(e js.IExpr) string {
	if _, y := envMember(e); y != nil {
		if name := c.key(y); envObjectName(name) {
			return name
		}
	}
	return ""
}

// summary returns a short text of what e is, for an entry key: its names
// with their trailing digits off, () for a call, [...] for a computed key and
// the keys of an object literal.
func (a *envAST) summary(e js.IExpr, depth int) string {
	if depth > 6 {
		return "..."
	}
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return envTrailingDigits.ReplaceAllString(string(n.Data), "$1")
	case *js.LiteralExpr:
		return string(n.Data[:min(len(n.Data), 40)])
	case *js.DotExpr:
		y, _ := envName(n.Y)
		if v, ok := n.Y.(*js.Var); ok {
			y = v.Data
		}
		return a.summary(n.X, depth+1) + map[bool]string{true: "?.", false: "."}[n.Optional] + string(y)
	case *js.IndexExpr:
		key := "..."
		a.loadTexts(n.Y, 0, func(text string, whole bool) {
			if whole && key == "..." {
				key = strconv.Quote(text)
			}
		})
		return a.summary(n.X, depth+1) + "[" + key + "]"
	case *js.CallExpr:
		return a.summary(n.X, depth+1) + "()"
	case *js.NewExpr:
		return "new " + a.summary(n.X, depth+1) + "()"
	case *js.ObjectExpr:
		var keys []string
		for _, p := range n.List {
			switch {
			case p.Spread:
				keys = append(keys, "..."+a.summary(p.Value, depth+1))
			case p.Name != nil && p.Name.Computed == nil:
				keys = append(keys, string(p.Name.Literal.Data))
			default:
				keys = append(keys, "[...]")
			}
		}
		text := "{" + strings.Join(keys, ", ") + "}"
		return text[:min(len(text), 120)]
	case *js.CondExpr:
		return a.summary(n.X, depth+1) + " ?: " + a.summary(n.Y, depth+1)
	case *js.BinaryExpr:
		return a.summary(n.X, depth+1) + " " + n.Op.String() + " " + a.summary(n.Y, depth+1)
	}
	return "..."
}

// loadOpen reports whether a branch of e (?:, || and ??) gives no string or
// literal start that loadTexts or loadHeads reads, so that a load of e may
// name any module or file.
func (a *envAST) loadOpen(e js.IExpr, depth int) bool {
	switch n := envUnwrap(e).(type) {
	case *js.CondExpr:
		return depth > 16 || a.loadOpen(n.X, depth+1) || a.loadOpen(n.Y, depth+1)
	case *js.BinaryExpr:
		if n.Op == js.OrToken || n.Op == js.NullishToken {
			return depth > 16 || a.loadOpen(n.X, depth+1) || a.loadOpen(n.Y, depth+1)
		}
	}
	read := false
	a.loadTexts(e, depth, func(string, bool) { read = true })
	a.loadHeads(e, depth, func(string) { read = true })
	return !read
}

// loadHeads passes yield the literal start of each + or template in e that
// loadTexts does not fold whole, such as "/workspace/" + name, or of a join
// or resolve from a literal.
func (a *envAST) loadHeads(e js.IExpr, depth int, yield func(string)) {
	if depth > 16 {
		return
	}
	switch n := envUnwrap(e).(type) {
	case *js.CondExpr:
		a.loadHeads(n.X, depth+1, yield)
		a.loadHeads(n.Y, depth+1, yield)
	case *js.BinaryExpr:
		if n.Op == js.OrToken || n.Op == js.NullishToken {
			a.loadHeads(n.X, depth+1, yield)
			a.loadHeads(n.Y, depth+1, yield)
		} else if n.Op == js.AddToken {
			a.loadHeads(n.X, depth+1, yield)
			a.loadTexts(n.X, depth+1, func(text string, whole bool) {
				if whole {
					yield(text)
				}
			})
		}
	case *js.TemplateExpr:
		if n.Tag == nil && len(n.List) > 0 {
			yield(strings.TrimSuffix(strings.TrimPrefix(string(n.List[0].Value), "`"), "${"))
		}
	case *js.CallExpr:
		path := envPath(envUnwrap(n.X))
		if (strings.HasSuffix(path, "join") || strings.HasSuffix(path, "resolve")) && len(n.Args.List) > 1 {
			if heads, whole := a.dirnameJoin(n, depth); !whole {
				for _, head := range heads {
					yield(head)
				}
			}
			a.loadTexts(n.Args.List[0].Value, depth+1, func(text string, whole bool) {
				if whole {
					yield(text + "/")
				}
			})
		}
		// An absolute part starts the path that resolve gives anew.
		for i := 1; strings.HasSuffix(path, "resolve") && i < len(n.Args.List); i++ {
			a.loadTexts(n.Args.List[i].Value, depth+1, func(text string, whole bool) {
				if whole && strings.HasPrefix(text, "/") {
					yield(text)
				}
			})
		}
	}
}

// loadTexts passes yield each string that e may be: whole for a literal, a
// constant, or a + or template of them, else only how it ends, as the last
// piece of a + or a template, or the last argument of a join or resolve. It
// passes either branch of ?:, || and ??, and the path of a new URL, its href
// or pathname, or fileURLToPath of one.
func (a *envAST) loadTexts(e js.IExpr, depth int, yield func(string, bool)) {
	if depth > 16 {
		return
	}
	switch n := envUnwrap(e).(type) {
	case *js.LiteralExpr:
		if n.TokenType == js.StringToken {
			yield(string(n.Data[1:len(n.Data)-1]), true)
		}
	case *js.Var:
		if value, ok := a.constant(n); ok {
			yield(value, true)
		}
	case *js.TemplateExpr:
		tail := strings.TrimSuffix(strings.TrimPrefix(string(n.Tail), "}"), "`")
		if n.Tag != nil {
		} else if len(n.List) == 0 {
			yield(strings.TrimPrefix(tail, "`"), true)
		} else if texts := a.templateTexts(n, tail, depth); texts != nil {
			for _, text := range texts {
				yield(text, true)
			}
		} else if tail != "" {
			yield(tail, false)
		} else {
			a.loadTexts(n.List[len(n.List)-1].Expr, depth+1, func(text string, _ bool) { yield(text, false) })
		}
	case *js.CondExpr:
		a.loadTexts(n.X, depth+1, yield)
		a.loadTexts(n.Y, depth+1, yield)
	case *js.BinaryExpr:
		if n.Op == js.OrToken || n.Op == js.NullishToken {
			a.loadTexts(n.X, depth+1, yield)
			a.loadTexts(n.Y, depth+1, yield)
		} else if n.Op == js.AddToken {
			a.loadTexts(n.Y, depth+1, func(right string, whole bool) {
				left := false
				if x, ok := envUnwrap(n.X).(*js.Var); ok && whole && envDirname(x) && strings.HasPrefix(right, "/") {
					yield("."+right, true) // __dirname + "/x.js", the file's own folder
					return
				}
				if whole {
					a.loadTexts(n.X, depth+1, func(text string, all bool) { left = true; yield(text+right, all) })
				}
				if !left && right != "" {
					yield(right, false)
				}
			})
		}
	case *js.CallExpr:
		if path := envPath(envUnwrap(n.X)); path == "String.fromCharCode" {
			var text []rune
			for _, arg := range n.Args.List {
				literal, _ := arg.Value.(*js.LiteralExpr)
				if literal == nil || arg.Rest {
					return
				}
				code, err := strconv.ParseUint(string(literal.Data), 0, 16)
				if err != nil {
					return
				}
				text = append(text, rune(code))
			}
			yield(string(text), true)
		} else if (strings.HasSuffix(path, "join") || strings.HasSuffix(path, "resolve")) && len(n.Args.List) > 0 {
			if texts, whole := a.dirnameJoin(n, depth); whole {
				for _, text := range texts {
					yield(text, true)
				}
				return
			}
			a.loadTexts(n.Args.List[len(n.Args.List)-1].Value, depth+1, func(text string, _ bool) { yield(text, false) })
		} else if (strings.HasSuffix(path, "fileURLToPath") || strings.HasSuffix(path, "pathToFileURL")) && len(n.Args.List) > 0 {
			a.loadTexts(n.Args.List[0].Value, depth+1, yield)
		}
	case *js.NewExpr:
		if strings.HasSuffix(envPath(envUnwrap(n.X)), "URL") && n.Args != nil && len(n.Args.List) > 0 {
			a.loadTexts(n.Args.List[0].Value, depth+1, yield)
		}
	case *js.DotExpr:
		if y, _ := envName(n.Y); string(y) == "href" || string(y) == "pathname" {
			a.loadTexts(n.X, depth+1, yield)
		}
	}
}

// dirnameJoin folds a join or resolve of __dirname, with a spread array's
// elements as parts. When every part folds whole (loadTexts) it returns,
// with whole true, each path it gives as a path from the file's own folder,
// an absolute part starting resolve anew. Otherwise it returns each start
// of the path up to the first part that does not fold, with that part's
// start (loadHeads); a spread adds none. Past 16 paths the one start is
// "/", which no load takes.
func (a *envAST) dirnameJoin(n *js.CallExpr, depth int) (texts []string, whole bool) {
	resolve := strings.HasSuffix(envPath(envUnwrap(n.X)), "resolve")
	if x, ok := envUnwrap(n.Args.List[0].Value).(*js.Var); !ok || !envDirname(x) {
		return a.literalJoin(n, depth, resolve)
	}
	paths := []string{"."}
	for _, arg := range envJoinArgs(n.Args.List[1:]) {
		var next []string
		all := !arg.Rest
		if all {
			a.loadTexts(arg.Value, depth+1, func(text string, w bool) {
				for _, from := range paths {
					if !resolve || !strings.HasPrefix(text, "/") {
						text = path.Join(from, text)
					}
					next = append(next, text)
				}
				all = all && w
			})
		}
		if len(next) > 16 {
			return []string{"/"}, false
		}
		if all && len(next) > 0 {
			paths = next
			continue
		}
		heads := []string{""}
		if !arg.Rest {
			a.loadHeads(arg.Value, depth+1, func(head string) { heads = append(heads, head) })
		}
		for _, head := range heads {
			for _, from := range paths {
				if resolve && strings.HasPrefix(head, "/") {
					texts = append(texts, head)
				} else if text := envFromFolder(path.Join(from, head)); strings.HasSuffix(head, "/") || head == "" {
					texts = append(texts, strings.TrimSuffix(text, "/")+"/")
				} else {
					texts = append(texts, text)
				}
			}
		}
		return texts, false
	}
	for _, text := range paths {
		texts = append(texts, envFromFolder(text))
	}
	return texts, true
}

// literalJoin returns each path that a join or resolve of parts that all
// fold whole (loadTexts) gives, as the load takes it: a join as Node joins
// it, and a resolve from the last absolute part, or from the root when none
// is, as the working folder it starts from is never the bundle.
func (a *envAST) literalJoin(n *js.CallExpr, depth int, resolve bool) ([]string, bool) {
	paths := []string{""}
	for _, arg := range envJoinArgs(n.Args.List) {
		var next []string
		all := !arg.Rest
		if all {
			a.loadTexts(arg.Value, depth+1, func(text string, w bool) {
				for _, from := range paths {
					if !resolve || !strings.HasPrefix(text, "/") {
						text = path.Join(from, text)
					}
					next = append(next, text)
				}
				all = all && w
			})
		}
		if !all || len(next) > 16 { // a part with no text leaves no path
			return nil, false
		}
		paths = next
	}
	for i, text := range paths {
		if resolve && !strings.HasPrefix(text, "/") {
			paths[i] = "/" + text
		}
	}
	return paths, true
}

// envFromFolder writes a cleaned path from a file's folder as a load takes
// it: ./ before a path that does not start with ../ or /.
func envFromFolder(text string) string {
	if strings.HasPrefix(text, "../") || strings.HasPrefix(text, "/") {
		return text
	}
	return "./" + text
}

// envJoinArgs returns the parts of a join or resolve, with the elements of
// a spread array in place of the spread; a hole is a part with no value.
func envJoinArgs(list []js.Arg) []js.Arg {
	var args []js.Arg
	for _, arg := range list {
		array, ok := envUnwrap(arg.Value).(*js.ArrayExpr)
		if !ok || !arg.Rest {
			args = append(args, arg)
			continue
		}
		for _, el := range array.List {
			args = append(args, js.Arg{Value: el.Value, Rest: el.Spread})
		}
	}
	return args
}

// templateTexts returns each text of a template whose every part folds to
// whole texts (loadTexts), such as `en${"v"}` or `${c ? "env" : "x"}`, or nil
// past 16 texts.
func (a *envAST) templateTexts(n *js.TemplateExpr, tail string, depth int) []string {
	texts := []string{""}
	for _, part := range n.List {
		var next []string
		whole := true
		if x, ok := envUnwrap(part.Expr).(*js.Var); ok && string(part.Value) == "`${" && envDirname(x) {
			texts = []string{"."} // `${__dirname}/x.js`, the file's own folder
			continue
		}
		a.loadTexts(part.Expr, depth+1, func(piece string, all bool) {
			for _, text := range texts {
				next = append(next, text+strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(string(part.Value), "`"), "}"), "${")+piece)
			}
			whole = whole && all
		})
		if texts = next; len(texts) == 0 || len(texts) > 16 || !whole {
			return nil
		}
	}
	for i := range texts {
		texts[i] += tail
	}
	return texts
}

// envLoadAllowed reports whether a load of kind may take text: a node: or
// bare module name (no ., / or \ at its start, no \ or : in it), a program
// with no /, \ or : in it that does not start with ., an argument of one, or
// how one ends, with none of them, or a file whose extension is one of
// envLoadExts.
func envLoadAllowed(text string, whole bool, kind byte, target bool) bool {
	switch {
	case kind == 'm' && whole && (strings.HasPrefix(text, "node:") || !strings.HasPrefix(text, ".") && !strings.HasPrefix(text, "/") && !strings.ContainsAny(text, `\:`)):
		return true
	case kind == 'p' && !strings.ContainsAny(text, `/\:`) && (!target || whole && !strings.HasPrefix(text, ".")):
		return true
	}
	return slices.Contains(envLoadExts, strings.ToLower(filepath.Ext(text))) && !strings.ContainsAny(text, "?#")
}
