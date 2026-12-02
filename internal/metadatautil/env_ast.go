// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
)

// envAST reads a file of a bundle as a syntax tree: the variables that a
// binding or an assignment in any scope gives process.env or such a variable,
// at each use that scopes resolve to them, and the helpers, functions with a
// plain parameter that is a key of such an object (env[k], k in env,
// Object.hasOwn(env, k), Reflect.get(env, k)), one hop deep. The tree has the
// offsets of its literals only, so a use takes the place of the next
// identifier of its name after the literal before it, when each stretch
// between literals holds as many of them as the tree has uses, or is unsure.
type envAST struct {
	buf         []byte
	base        uintptr
	second, bad bool
	env         map[*js.Var]bool
	flows       map[*js.Var][]*js.Var // each variable that may get what a variable holds
	keyed       []envKeyed
	params      map[*js.Var]envParam
	writes      map[*js.Var]int
	imported    map[string]bool // names an import binds, which are no constants
	values      map[*js.Var]string
	helpers     map[envFn][]int
	want        map[string]bool
	refs        []envRef
	pending     map[string][]int
	reads       []int
	prev        int
	keys        [][2]int // a ref and the index of its value in strs
	strs        []string
	calls       []envASTCall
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

// envKeyed is a key p of an object: process.env when direct, else maybe v.
type envKeyed struct {
	direct bool
	v, p   *js.Var
}

// envRef is a use of a variable whose place envAST finds: at is -1 until found.
type envRef struct {
	name    string
	at, gap int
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

// isEnvProcessExpr reports whether e is process, global.process or require("process").
func (a *envAST) isEnvProcessExpr(e js.IExpr) bool {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return isEnvProcessObject(string(n.Data), nil)
	case *js.DotExpr:
		y, ok := envName(n.Y)
		return ok && isEnvProcessName(string(y)) && envGlobal(n.X)
	case *js.IndexExpr:
		y, ok := envLiteralString(n.Y)
		return ok && isEnvProcessName(y) && envGlobal(n.X)
	case *js.CallExpr:
		x, ok := n.X.(*js.Var)
		y, _ := envLiteralString(envArg(n, 0))
		return ok && string(x.Data) == "require" && strings.TrimPrefix(y, "node:") == "process"
	}
	return false
}

func envGlobal(e js.IExpr) bool {
	x, ok := envUnwrap(e).(*js.Var)
	return ok && slices.Contains([]string{"global", "globalThis", "window", "self"}, string(x.Data))
}

func envArg(call *js.CallExpr, n int) js.IExpr {
	if n < len(call.Args.List) && !call.Args.List[n].Rest {
		return call.Args.List[n].Value
	}
	return nil
}

// envObject reports whether e is process.env, or else the variable it is.
func (a *envAST) envObject(e js.IExpr) (bool, *js.Var) {
	switch n := envUnwrap(e).(type) {
	case *js.Var:
		return false, envRoot(n)
	case *js.DotExpr:
		y, ok := envName(n.Y)
		return ok && string(y) == "env" && a.isEnvProcessExpr(n.X), nil
	case *js.IndexExpr:
		y, ok := envLiteralString(n.Y)
		return ok && y == "env" && a.isEnvProcessExpr(n.X), nil
	}
	return false, nil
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
		case isEnvIdentByte(c) || c == '\\' || c >= 0x80:
			start := i
			for i < end && (isEnvIdentByte(a.buf[i]) || a.buf[i] == '\\' || a.buf[i] >= 0x80) {
				i++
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

func (a *envAST) ref(v *js.Var, role int) {
	root, name := envRoot(v), string(v.Data)
	if !a.second && role == envRoleBind {
		a.writes[root]++
	}
	if !a.second || !a.want[name] {
		return
	}
	if a.pending[name] = append(a.pending[name], len(a.refs)); role == envRoleRead && a.env[root] {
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
		a.expr(n.Init, envRoleBind)
		a.seq(n.Value, n.Body)
	case *js.SwitchStmt:
		a.seq(n.Init)
		for _, c := range n.List {
			a.seq(c.Cond)
			a.stmts(c.List)
		}
	case *js.ReturnStmt:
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
		if a.imported[string(n.Default)] = true; !a.second {
			for _, alias := range n.List {
				a.imported[string(alias.Name)], a.imported[string(alias.Binding)] = true, true
			}
		}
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
	if !ok {
		a.expr(element.Default, envRoleRead)
		return
	}
	if value, ok := envLiteralString(element.Default); decl && ok && !a.second {
		a.values[envRoot(v)] = value
	}
	a.value(element.Default, v, envFn{v: envRoot(v)})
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
	a.propertyName(n.Name.PropertyName)
	a.function(envFn{name: envPropertyName(n.Name.PropertyName)}, n.Params, n.Body)
}

func (a *envAST) expr(e js.IExpr, role int) { a.walk(e, nil, envFn{}, role) }

// value passes e, whose value to (if any) or the function fn may get: through
// a group, the last of a comma list, either branch of ?:, || or ??, and the
// right of &&.
func (a *envAST) value(e js.IExpr, to *js.Var, fn envFn) { a.walk(e, to, fn, envRoleRead) }

func (a *envAST) walk(e js.IExpr, to *js.Var, fn envFn, role int) {
	if direct, _ := a.envObject(e); to != nil && direct && !a.second {
		a.env[envRoot(to)] = true
	}
	switch n := e.(type) {
	case *js.Var:
		if to != nil {
			if !a.second {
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
		for _, element := range n.List {
			switch {
			case element.StaticBlock != nil:
				a.stmt(element.StaticBlock)
			case element.Method != nil:
				a.method(element.Method)
			default:
				a.propertyName(element.Name.PropertyName)
				a.value(element.Init, nil, envFn{name: envPropertyName(element.Name.PropertyName)})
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
				a.method(method)
			} else if role == envRoleBind {
				a.expr(property.Value, role)
			} else {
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
		a.expr(n.X, envRoleRead)
		a.expr(n.Y, envRoleRead)
	case *js.IndexExpr:
		a.expr(n.X, envRoleRead)
		key, ok := n.Y.(*js.Var)
		if !ok {
			a.expr(n.Y, envRoleRead)
			return
		}
		direct, v := a.key(n.X, key)
		refs := len(a.refs)
		if a.ref(key, envRoleRead); len(a.refs) > refs && (direct || a.env[v]) {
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
		a.call(n)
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
		if op < 4 {
			a.value(n.Y, x, envFn{v: envRoot(x)})
			return
		}
	case *js.DotExpr:
		a.expr(x, envRoleRead)
		if y, ok := envName(x.Y); ok && op == 0 {
			a.value(n.Y, nil, envFn{name: string(y)})
			return
		}
	default:
		a.expr(x, envRoleBind)
	}
	a.expr(n.Y, envRoleRead)
}

// key notes in pass one that k may be a key of object, and returns envObject.
func (a *envAST) key(object, k js.IExpr) (bool, *js.Var) {
	direct, v := a.envObject(object)
	if key, ok := k.(*js.Var); ok && !a.second {
		a.keyed = append(a.keyed, envKeyed{direct, v, envRoot(key)})
	}
	return direct, v
}

// envPresence names the calls that check a key of an object, by callee.
var envPresence = map[string]bool{"Object.hasOwn": true, "Reflect.get": true, "Reflect.has": true, "Object.prototype.hasOwnProperty.call": true}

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

func (a *envAST) call(n *js.CallExpr) {
	if x, ok := n.X.(*js.DotExpr); ok && envPath(x) == envPath(x.X)+".hasOwnProperty" {
		a.key(x.X, envArg(n, 0))
	} else if envPresence[envPath(n.X)] {
		a.key(envArg(n, 0), envArg(n, 1))
	}
	call := envASTCall{ref: -1, at: -1, optional: n.Optional, args: n.Args.List}
	switch x := envUnwrap(n.X).(type) {
	case *js.Var:
		call.fn = envFn{v: envRoot(x)}
	case *js.DotExpr:
		if y, ok := envName(x.Y); ok {
			call.fn, call.at = envFn{name: string(y)}, a.offset(y)
		}
	}
	refs := len(a.refs)
	a.expr(n.X, envRoleRead)
	if call.places = a.helpers[call.fn]; len(call.places) > 0 {
		if call.fn.v != nil && len(a.refs) > refs {
			call.ref = len(a.refs) - 1
		}
		a.calls = append(a.calls, call)
	}
	a.args(n.Args.List)
}

// constant returns the string of a variable bound once, to a string.
func (a *envAST) constant(v *js.Var) (string, bool) {
	value, ok := a.values[envRoot(v)]
	return value, ok && a.writes[envRoot(v)] == 1 && !a.imported[string(v.Data)]
}

// analyze reads the tree once for the variables that hold process.env, the
// helpers and the constants, then once more for the places of their uses.
func (a *envAST) analyze(ast *js.AST) {
	a.env, a.flows, a.params = map[*js.Var]bool{}, map[*js.Var][]*js.Var{}, map[*js.Var]envParam{}
	a.writes, a.values, a.helpers, a.imported = map[*js.Var]int{}, map[*js.Var]string{}, map[envFn][]int{}, map[string]bool{}
	a.stmts(ast.List)
	for work := slices.Collect(maps.Keys(a.env)); len(work) > 0; {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		for _, to := range a.flows[v] {
			if !a.env[to] {
				a.env[to], work = true, append(work, to)
			}
		}
	}
	a.want = map[string]bool{}
	for v := range a.env {
		a.want[string(v.Data)] = true
	}
	for _, k := range a.keyed {
		if k.direct || a.env[k.v] {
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
	if len(a.want) == 0 && len(a.helpers) == 0 {
		return
	}
	a.second, a.prev, a.pending = true, 0, map[string][]int{}
	a.stmts(ast.List)
	a.place(len(a.buf))
}

// envASTFile reads the file at at of the bundle, or reports it does not parse.
func envASTFile(text string, at int) (a *envAST, ok bool) {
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
	for i := range a.refs {
		if a.refs[i].gap += at; a.refs[i].at >= 0 && !a.bad {
			a.refs[i].at += at
		} else {
			a.refs[i].at = -1
		}
	}
	return a, true
}

// envASTScan reads each file of src, before its line ends change, with envAST:
// a receiver for each use of a variable that holds process.env, each constant
// key by its offset, and the lookups of the arguments of each helper call.
func envASTScan(src string, files []string, add func(string, bool) bool, families, dynamic envUses) (reads []envReceiver, keys map[int]string, lookups []envLookup) {
	keys = map[int]string{}
	at := 0
	for n, text := range strings.Split(src, envFileSeparator) {
		start, name := at, strconv.Itoa(n+1)
		if at += len(text) + len(envFileSeparator); n < len(files) {
			name = files[n]
		}
		shellScanned.Add(uint64(2 * len(text)))
		a, ok := envASTFile(text, start)
		if !ok {
			dynamic.add("unsure parse-error "+name, start)
			continue
		}
		for _, r := range a.reads {
			if ref := a.refs[r]; ref.at < 0 {
				dynamic.add("unsure place "+ref.name, ref.gap)
			} else {
				reads = append(reads, envReceiver{start: ref.at, end: ref.at + len(ref.name), direct: true, positional: true, text: envTrailingDigits.ReplaceAllString(ref.name, "$1")})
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
	return reads, keys, lookups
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
