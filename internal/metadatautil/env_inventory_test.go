// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
)

// TestParseBundleEnv covers each read form, and shows that each use of
// process.env that no rule reads, or that hands out the whole of it, is a
// dynamic entry.
func TestParseBundleEnv(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ src, want string }{
		// One case per read form and per fail-closed rule.
		{`const a = process.env.DIRECT_DOT;`, "name DIRECT_DOT"},
		{`const b = process2.env["DIRECT_BRACKET"];`, "name DIRECT_BRACKET"},
		{"const b = process.env[`TEMPLATE_KEY`];", "name TEMPLATE_KEY"},
		{`if ("IN_CHECK" in process.env) {}`, "name IN_CHECK"},
		{`if (Object.hasOwn(process.env, "HAS_OWN")) {}`, "name HAS_OWN"},
		{`const { DESTRUCTURED, OTHER: renamed } = process.env;`, "name DESTRUCTURED"},
		{`const { DESTRUCTURED, OTHER: renamed } = process.env;`, "name OTHER"},
		{`const c = env2.ALIAS_NAME;`, "name ALIAS_NAME"},
		{`const e = (0, core_1.getStringFromEnv)("HELPER_NAME");`, "name HELPER_NAME"},
		{"const f = readFileFromEnv(`SIGNAL_${signal}_ENDPOINT`);", "family SIGNAL_*_ENDPOINT"},
		{"const g = process.env[`TEMPLATE_${key.toUpperCase()}`];", "family TEMPLATE_*"},
		{`const KEY_CONST = "FROM_CONST"; process.env[KEY_CONST];`, "name FROM_CONST"},
		{`const ids = { flag: "FROM_PROP" }; process.env[ids.flag];`, "name FROM_PROP"},
		{`const h = process.env[someName2];`, "dynamic someName"},
		{`const i = getEnv("npm_config_" + proto + "_proxy");`, "family npm_config_*"},
		{`["CI_ONE", "CI_TWO"].some((sign) => sign in env)`, "name CI_TWO"},
		{`for (const key of Object.keys(process.env)) {}`, "dynamic Object.keys(process.env)"},
		{`isSectionEnabled("coreMandates");`, "name GEMINI_PROMPT_COREMANDATES"},
		{`x = globalThis.process.env;`, "dynamic = globalThis.process.env ;"},
		{`const e = process.env;`, "dynamic = process.env ;"},
		{`const {env: e2} = process;`, "dynamic {env} = process"},
		{`const { argv, env } = process3;`, "dynamic {env} = process"},
		{`x = process["env"];`, `dynamic = process["env"] ;`},
		{`x = process?.["env"].BRACKETED_ENV;`, "name BRACKETED_ENV"},
		{`Reflect.get(process.env, key);`, "dynamic ( process.env ,"},
		{`Reflect.get(process.env, "REFLECTED");`, "name REFLECTED"},
		{`Object.getOwnPropertyNames(process.env);`, "dynamic Object.getOwnPropertyNames(process.env)"},
		{`Object.entries(process.env);`, "dynamic Object.entries(process.env)"},
		{`x = {...process.env};`, "dynamic ... process.env }"},
		{`Object.assign({}, process.env);`, "dynamic , process.env )"},
		{`run(process.env);`, "dynamic ( process.env )"},
		{`x = process /* a */ . /* b */ env // c` + "\n" + `  .COMMENTED;`, "name COMMENTED"},
		{`x = process.env /* a */ ;`, "dynamic = process.env ;"},
		{`x = process.env[` + strings.Repeat("k", 130) + `];`, "dynamic process.env[...]"},
		{`x = process.env[key`, "dynamic process.env[...]"},
		{`x = node_process.env.NODE_PROCESS_NAME;`, "name NODE_PROCESS_NAME"},
		{`x = PROCESS.env?.UPPER_PROCESS_NAME;`, "name UPPER_PROCESS_NAME"},
		{`x = node_process.env;`, "dynamic = node_process.env ;"},
		{`x = PROCESS.env.MixedCase;`, "name MixedCase"},
		{`x = process.env?.OPTIONAL_NAME;`, "name OPTIONAL_NAME"},
		{`x = process?.env?.["OPTIONAL_BRACKET"];`, "name OPTIONAL_BRACKET"},
		{`x = process.env?.[key2];`, "dynamic key"},
		{`const { KEPT, ...rest } = process.env;`, "dynamic {...} = process.env"},
		{`x = process.env[UNASSIGNED_KEY];`, "dynamic UNASSIGNED_KEY"},
		{`const LOWER_KEY = "lowercase"; x = process.env[LOWER_KEY];`, "dynamic LOWER_KEY"},
		{`if ("PACKED"in process.env) {}`, "name PACKED"},
		{`x = process.env ?? {};`, "dynamic = process.env ?"},
		// The backstop: an env property, key, destructuring or import that no
		// rule reads, whatever the object, and a computed key on process.
		{`x = require("process").env;`, "dynamic ).env"},
		{`x = (0, process).env;`, "dynamic ).env"},
		{`x = globalThis["process"].env;`, "dynamic ].env"},
		{"x = process[`env`];", `dynamic = process["env"] ;`},
		{`x = process["e" + "nv"];`, "dynamic process[...]"},
		{`x = PROCESS?.[key];`, "dynamic PROCESS[...]"},
		{`import {env as E} from "process";`, "dynamic import {env} from process"},
		{`import q from "node:process"; x = q.env;`, "dynamic = q.env ;"},
		{`x = options.env.lowercase;`, "dynamic options.env"},
		{`const { env } = other;`, "dynamic {env} = other"},
		{`x = process.\u{65}nv;`, "dynamic = process.env ;"},
		{`x = process.\u0065nv.ESCAPED_NAME;`, "name ESCAPED_NAME"},
		{`x = process_1.env;`, "dynamic = process_.env ;"},
		{`x = process.\u{0000065}nv.LONG_ESCAPE;`, "name LONG_ESCAPE"},
		// Rounds 6 and 7: escapes, regular expressions, templates and long comments near
		// a binding, member calls, __proto__, unclosed strings, a helper call in a string.
		{`const KEY = "K_NAME"; function f(KEY, q = "\"") { g(";"); return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; [KEY, y = "\";"] = arr; process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; for (const [KEY, s = "\";"] of xs) process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; ({ KEY, s = "\"}" } = o); process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /;/) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /\)/) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /[)]/) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /"/) { g("x;"); return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; f = (KEY, r = /;/) => process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; [KEY, q = a\u0028;] = arr; process.env[KEY];`, "dynamic KEY"},
		{"const KEY = \"K_NAME\"; function f(KEY, q = `${\"`\"}`) { g(\";\"); return process.env[KEY]; }", "dynamic KEY"},
		{`const T = { k: "A_NAME", f: function () { this.k = q; } }; T.f(); process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", f: function () { return this; } }; T.f().k = q; process.env[T.k];`, "dynamic T.k"},
		{`function g() { this.k = q; } const T = { k: "A_NAME", f: g }; T.f?.(); process.env[T.k];`, "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: g }; T.f``; process.env[T.k];", "dynamic T.k"},
		{`x = process./*` + strings.Repeat("c", 1100) + `*/env;`, "dynamic */ env"},
		{`x = process/*` + strings.Repeat("c", 1100) + `*/?.env;`, "dynamic */ env"},
		{"x = getEnv(\"a fooEnv('B_NAME') b\");", "!name B_NAME"},
		{`const KEY = "K_NAME"; [KEY, s = "` + strings.Repeat("s", 300) + `"] = q; process.env[KEY];`, "dynamic KEY"},
		{`x = process.env[T.k]; const T = { k: "A_NAME", s: "x }`, "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; (T.f)(); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; ((T.f))(); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; ((T.f) )(); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; (T.f)`x`; process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; x = (T.f) (); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; (T.f\n)(); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; (T.f /*" + strings.Repeat("c", 1100) + "*/)(); process.env[T.k];", "dynamic T.k"},
		{`const T = { __proto__: { get x() { this.k = q; } }, k: "A_NAME" }; T.x; process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", __proto__: P }; process.env[T.k];`, "dynamic T.k"},
		{"const KEY = \"K_NAME\"; KEY /*" + strings.Repeat("c", 1100) + "*/ = q; process.env[KEY];", "dynamic KEY"},
		{"const KEY = \"K_NAME\"; KEY //" + strings.Repeat("c", 1100) + "\n = q; process.env[KEY];", "dynamic KEY"},
		{"const KEY = \"K_NAME\"; [KEY] /*" + strings.Repeat("c", 1100) + "*/ = arr; process.env[KEY];", "dynamic KEY"},
		{"const KEY = \"K_NAME\"; for (const KEY /*" + strings.Repeat("c", 1100) + "*/ of xs); process.env[KEY];", "name K_NAME"}, // scopes tell the two apart
		{"const KEY = \"K_NAME\"; f = KEY /*" + strings.Repeat("c", 1100) + "*/ => 1; process.env[KEY];", "name K_NAME"},          // scopes tell the two apart
		{"const KEY = \"K_NAME\"; KEY /*" + strings.Repeat("c", 1100) + "*/ ++; process.env[KEY];", "dynamic KEY"},
		{"const KEY = \"K_NAME\"; function f(KEY /*" + strings.Repeat("c", 1100) + "*/) { return process.env[KEY]; } process.env[KEY];", "dynamic KEY"},
		{"const T = { k: \"A_NAME\" }; T.k /*" + strings.Repeat("c", 1100) + "*/ = q; process.env[T.k];", "dynamic T.k"},
		// Round 3: a key that is only part of an operand, a value that is not
		// a literal, and quoted, nested or method forms name nothing.
		{`Object.hasOwn(process.env, "GEMINI_" + name);`, "dynamic ( process.env ,"},
		{`Reflect.get(process.env, "PREFIX_" + n);`, "!name PREFIX_"},
		{`if (prefix + "_TOKEN" in process.env) {}`, "dynamic in process.env"},
		{`if (cfg["LIST"].some((n) => n in process.env)) {}`, "!name LIST"},
		{`let envVar = "https_proxy"; x = process.env[setting.envVar];`, "dynamic setting.envVar"},
		{`let tag = {envVar: "HTTPS_PROXY"}; x = process.env[tag.envVar];`, "dynamic tag.envVar"},
		{`const KEY = "A_NAME"; KEY = userInput; x = process.env[KEY];`, "dynamic KEY"},
		{`const T = {k: "B_NAME"}; T.k += s; x = env[T.k];`, "!name B_NAME"},
		{`const {"env": e} = process;`, "dynamic {env} = process"},
		{`const {["env"]: e} = process;`, "dynamic {env} = process"},
		{`x = Reflect.get(process, "env");`, "dynamic process handed out"},
		{`x = Object.getOwnPropertyDescriptor(process, "env");`, "dynamic process handed out"},
		{`import {"env" as e} from "process";`, "dynamic import {env} from process"},
		{`const {env = {}} = process;`, "dynamic {env} = process"},
		{`const {env: e = {}} = process;`, "dynamic {env} = process"},
		{`const {process: {env}} = globalThis;`, "dynamic {env} = globalThis"},
		{`const f = ({env}) => env;`, "dynamic {env} parameter"},
		{`x = process.env.hasOwnProperty(name);`, "dynamic process.env.hasOwnProperty"},
		{`x = process.env.hasOwnProperty.call(process.env, n);`, "!name hasOwnProperty"},
		{`x = process.env.lookup(name);`, "dynamic process.env.lookup"},
		{`const b = {x: "D_NAME"}; const a = {b: "F_NAME"}; process.env[a.b]; process.env[b.x];`, "name F_NAME"},
		{`if (cfg?.["LIST"].some((n) => n in process.env)) {}`, "!name LIST"},
		{`x = (0, process)[k];`, "dynamic process handed out"},
		{`const T = {k: "B_NAME"}; const k = s; x = env[T.k];`, "name B_NAME"},
		{`const T = {k: s}; const R = {k: "C_NAME"}; { const T = {k: "C_NAME"}; } x = env[T.k];`, "!name C_NAME"},
		{"x = process.env[`${k}`];", "dynamic `${k}`"},
		{"x = getEnv(`${k}`);", "dynamic getEnv(`${k}`)"},
		{`x = require("process")[k];`, "dynamic process[...]"},
		{`x = globalThis["process"]["e" + "nv"];`, "dynamic process[...]"},
		{`const p = process; x = p["e" + "nv"];`, "dynamic p[...]"},
		// Round 4: whole literals, own object members, rebinding, long patterns.
		{`const PRE = "GEMINI_" + n; x = process.env[PRE];`, "dynamic PRE"},
		{`const A = "A_NAME".toLowerCase(); x = process.env[A];`, "!name A_NAME"},
		{`const T = {k: "B_NAME" + q}; x = process.env[T.k];`, "dynamic T.k"},
		{"const NL = \"NL_NAME\"\nx = process.env[NL];", "name NL_NAME"},
		{"const NL = \"NL_NAME\"\n+ q; x = process.env[NL];", "dynamic NL"},
		{`const T = {j, k: "S_NAME"}; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = {k: "S_NAME", ...q}; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = {k: "W_NAME"}; T[p] = q; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = {k: "W_NAME"}; Reflect.set(T, "k", q); x = process.env[T.k];`, "dynamic T.k"},
		{`const T = {k: "W_NAME"}; ({a: T.k} = q); x = process.env[T.k];`, "dynamic T.k"},
		{`const T = {k: "W_NAME"}; for (T . k of q); x = process.env[T.k];`, "dynamic T.k"},
		{`const T = {k: "W_NAME"}; process.env[T.k] = q;`, "name W_NAME"},
		{`const R = {k: "U_NAME"}; x = process.env[U.k];`, "dynamic U.k"},
		{`x = process.env[T.k]; const T = {k: "E_NAME"`, "dynamic T.k"},
		{"{ const U = q\nk: \"U_NAME\" } x = process.env[U.k];", "dynamic U.k"},
		{`const U = {a: q}; const R = {k: "U_NAME"}; x = process.env[U.a.k];`, "dynamic U.a.k"},
		{`const KEY = "K_NAME"; ({KEY} = q); x = process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; for (KEY in q); x = process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; { const [KEY] = q; x = process.env[KEY]; }`, "dynamic KEY"},
		{`import {KEY} from "pkg"; const KEY = "K_NAME"; x = process.env[KEY];`, "dynamic KEY"},
		{`import * as KEY from "pkg"; const KEY = "K_NAME"; x = process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; [KEY.x] = q; x = process.env[KEY];`, "name K_NAME"},
		{`const KEY = "K_NAME"; [KEY, ` + strings.Repeat("a, ", 120) + `b] = q; x = process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(a, KEY) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; try {} catch (KEY) { x = process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; f = KEY => process.env[KEY];`, "dynamic KEY"},
		{`const {KEY = "K_NAME"} = q; x = process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; if (KEY in q) process.env[KEY] = 1;`, "name K_NAME"},
		{`export { KEY, ` + strings.Repeat("a, ", 120) + `b }; import {KEY} from "./c.js"; const KEY = "K_NAME"; x = process.env[KEY];`, "name K_NAME"},
		{"const {env, " + strings.Repeat("a, ", 120) + "b} = process;", "dynamic {env} pattern"},
		{`const {env = [a]} = process;`, "dynamic {env} = process"},
		{`const {env = f(a)} = process;`, "dynamic {env} = process"},
		{"f(a, env, b);" + strings.Repeat(" a;", 120), "!dynamic {env} pattern"},
		{"f(a, env.k" + strings.Repeat(", a", 120) + "}", "!dynamic {env} pattern"},
		{"x = /\\/\\//.test(s) && process\n  .env.SLASHED_NAME;", "name SLASHED_NAME"},
		{`const p = require("node:process"); x = p[k];`, "dynamic p[...]"},
		{`const p = globalThis.process; x = p[k];`, "dynamic p[...]"},
		{`const p = c ? process : q;` + strings.Repeat(" ", 5000) + `x = p[k];`, "dynamic p[...]"},
		{`x = get(process, "env.GOT_NAME");`, "dynamic process handed out"},
		{`x = get(process, ["env", "GOT_NAME"]);`, "dynamic process handed out"},
		{`x = process.env["_" + a];`, `dynamic "_" + a`},
		{`x = getEnv("__" + a);`, `dynamic getEnv("__" + ...)`},
		// Round 5: aliases in import and export lists, member values, rest, function and class.
		{"const KEY = \"A_NAME\"\nin o; process.env[KEY]", "dynamic KEY"},
		{`import { X as KEY } from "./chunk-A.js"; x = process.env[KEY]; const KEY = "A_NAME";`, "dynamic KEY"},
		{`export { X as KEY }; const KEY = "A_NAME"; import {KEY} from "./c.js"; x = process.env[KEY];`, "dynamic KEY"},
		{`const T = { k: "A_NAME", s: "}", k: user }; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", s: "\"}", k: user }; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", s: '\'}', k: user }; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", r: /}/, k: user }; x = process.env[T.k];`, "dynamic T.k"},
		{"const T = { k: \"A_NAME\", s: `}`, k: user }; x = process.env[T.k];", "dynamic T.k"},
		{`const T = { k: "A_NAME", k: "B_NAME" }; x = process.env[T.k];`, "dynamic T.k"},
		{`const KEY = "K_NAME"; [...KEY] = q; x = process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; { function KEY() {} x = process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; { function* KEY() {} x = process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; { class KEY {} x = process.env[KEY]; }`, "dynamic KEY"},
		{"x = /\\/\\//.test(s) && f(a)\n  .env;", "dynamic ).env"},
		{`const p = process; x = p?.[k];`, "dynamic p[...]"},
		{`if ('SINGLE_IN' in process.env) {}`, "name SINGLE_IN"},
		// Round 8: each class fails closed. A call after any ), ?., space or
		// comment; an object literal that is not a whole operand; a pattern after
		// a keyword; a destructuring assignment whose value is used; a pattern
		// with a comment; a // after a string or regular expression; a process
		// object or alias handed out; an update after a space.
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; (T.f)/**/?.(); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; ((T.f)/**/)(); process.env[T.k];", "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; ((T.f)\n// c\n)(); process.env[T.k];", "dynamic T.k"},
		{`const T = { k: "A_NAME" }[q]; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME" } && U; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME" } ? U : V; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME" } || U, W = 1; x = process.env[T.k];`, "dynamic T.k"},
		{"const T = {\n k: \"A_NAME\"\n}\n.constructor(U); x = process.env[T.k];", "dynamic T.k"},
		{`var KEY = "K_NAME"; if (c) g(); else [KEY] = q; x = process.env[KEY];`, "dynamic KEY"},
		{`var KEY = "K_NAME"; function f(){ return [KEY] = q; } f(); x = process.env[KEY];`, "dynamic KEY"},
		{`var KEY = "K_NAME"; do [KEY] = q; while (0); x = process.env[KEY];`, "dynamic KEY"},
		{`var KEY = "K_NAME"; function* f(){ yield [KEY] = q; } x = process.env[KEY];`, "dynamic KEY"},
		{`var KEY = "K_NAME"; switch (1) { case [KEY] = q: } x = process.env[KEY];`, "dynamic KEY"},
		{`var KEY = "K_NAME"; if (c) [KEY] = q; x = process.env[KEY];`, "dynamic KEY"},
		{`let A_NAME; x = ({A_NAME} = process.env).SECRET_NAME;`, "dynamic {...} = process.env )"},
		{`let A_NAME; x = ({A_NAME} = process.env)[k];`, "dynamic {...} = process.env )"},
		{`let A_NAME; y = {A_NAME} = process.env; z = y.X;`, "dynamic {...} = process.env ;"},
		{`let A_NAME; f({A_NAME} = process.env);`, "dynamic {...} = process.env )"},
		{`f = function () { return ({A_NAME} = process.env); };`, "dynamic {...} = process.env )"},
		{"const { SECRET_NAME, // the {\n B_NAME } = process.env;", "dynamic {...} = process.env ;"},
		{`const { SECRET_NAME /*{*/, B_NAME } = process.env;`, "!name B_NAME"},
		{"f(\"\\\"typeof//\",\nprocess.env);", "dynamic , process.env )"},
		{"x = \"a\\\"b//c\" + process\n.env.SECRET_NAME;", "name SECRET_NAME"},
		{"x = /ab//2 + process\n.env[k];", "dynamic k"},
		{`x = Reflect.get(process, k).SECRET_NAME;`, "dynamic process handed out"},
		{`x = Object.getOwnPropertyDescriptor(process, k).value;`, "dynamic process handed out"},
		{`x = Object.entries(process);`, "dynamic process handed out"},
		{`const {[k]: e} = process; x = e.SECRET_NAME;`, "dynamic process handed out"},
		{`x = {...process};`, "dynamic process handed out"},
		{`x = Reflect.get(require("process"), "env");`, `dynamic require("process") handed out`},
		{`x = Reflect.get(globalThis["process"], "env");`, `dynamic globalThis["process"] handed out`},
		{`function f() { return process; }`, "dynamic process handed out"},
		{`f(a, process);`, "dynamic process handed out"},
		{`x = f(node_process);`, "dynamic node_process handed out"},
		{`x = f(PROCESS);`, "dynamic PROCESS handed out"},
		{`const {process: p} = globalThis; x = p[k];`, "dynamic process handed out"},
		{`const {p} = {p: process}; x = p[k];`, "dynamic process handed out"},
		{"const p = process\nconst x = p[k];", "dynamic p[...]"},
		{"const p = process; x = f(p);", "dynamic p handed out"},
		{"const p = process; x = p /* c */ .env.SECRET_NAME;", "name SECRET_NAME"},
		{"const p = process; x = p\n['env'];", "dynamic = p[\"env\"] ;"},
		{`const KEY = "K_NAME"; ++ KEY; x = process.env[KEY];`, "dynamic KEY"},
		{`const T = { k: "A_NAME" }; ++ T.k; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME" }; delete T.k; x = process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", r: /"/, k: "B_NAME", t: /"/ }; x = process.env[T.k];`, "dynamic T.k"},
		{"const T = { k: \"A_NAME\", r: `\"`, k: \"B_NAME\", t: `\"` }; x = process.env[T.k];", "dynamic T.k"},
		// Each layer of the round 8 rules on its own: a throw before [, a used
		// value after a whole statement, a pattern at the start of what is read, a
		// comment, regular expression or // in a pattern, and a line that the
		// comment scan cannot read for certain.
		{`var KEY = "K_NAME"; function f(){ throw [KEY] = q; } x = process.env[KEY];`, "dynamic KEY"},
		{`let A_NAME; ({A_NAME} = process.env).SECRET_NAME;`, "dynamic {...} = process.env )"},
		{`let A_NAME; x;` + strings.Repeat(" ", 500) + `({A_NAME} = process.env);`, "dynamic {...} = process.env )"},
		{`const { A_NAME /* , B */ } = process.env;`, "name A_NAME"},
		{`const { A_NAME = /x/, B_NAME } = process.env;`, "dynamic {...} = process.env ;"},
		{"const { SECRET_NAME, // let {\n B_NAME } = process.env;", "dynamic {...} = process.env ;"},
		{"x = a / b // typeof\nprocess.env;", "dynamic / process.env ;"},
		{"x = `a\n\\x // typeof\nprocess.env`;", "dynamic / process.env `"},
		{"f(`a//b`,\nprocess.env);", "dynamic / process.env )"},
		{"/* c\n// d */ process\n.env.SECRET_NAME;", "name SECRET_NAME"},
		{"x = \"// typeof\\\n\" +\nprocess.env;", "dynamic + process.env ;"},
		// Round 9: every use of a process object, an alias or a "process"
		// string is handed out but the read forms the extractor resolves: an
		// import, a class field, a string outside require() and obj[], a long
		// comment, a [ after any reserved word, and a template placeholder.
		{`import p from "process"; const k = "env"; x = p[k].FOO;`, "dynamic p[...]"},
		{`import * as p from "node:process"; g(p);`, "dynamic p handed out"},
		{`import * as p from "node:process"; g(p.default);`, "dynamic p handed out"},
		{`import p from "node:process"; x = p.env.SECRET_NAME;`, "name SECRET_NAME"},
		{`import { default as p } from "process"; p[k];`, `dynamic "process" handed out`},
		{`import("process").then(m => m.default[k]);`, `dynamic "process" handed out`},
		{`export { process as p };`, "dynamic process handed out"},
		{`const p = process; export { p as q };`, "dynamic p handed out"},
		{`class C { p = process; m() { return this.p[k] } }`, "dynamic p[...]"},
		{`class C { p = process; m() { f(this.p) } }`, "dynamic this.p handed out"},
		{`class C { #p = process; m() { f(this.#p) } }`, "dynamic this.#p handed out"},
		{`class C { static p = process } f(C.p);`, "dynamic C.p handed out"},
		{`const p = require2("process"); p[k];`, `dynamic "process" handed out`},
		{`const p = process.getBuiltinModule("process"); p[k];`, `dynamic "process" handed out`},
		{`const p = Reflect.get(globalThis, "process"); p[k];`, `dynamic "process" handed out`},
		{"f(require\n(\"process\"));", `dynamic "process" handed out`},
		{`const {"process": p} = globalThis; p[k];`, `dynamic "process" handed out`},
		{`const {["process"]: p} = globalThis; p[k];`, `dynamic "process" handed out`},
		{`const RESOURCE = "process";`, `dynamic "process" handed out`},
		{`require("process")?.[k];`, "dynamic process[...]"},
		{`f(require("process").default);`, `dynamic require("process") handed out`},
		{`globalThis["proc" + "ess"]["e" + "nv"]["FOO"];`, "dynamic globalThis[...]"},
		{`f(globalThis);`, "dynamic globalThis handed out"},
		{"f(process /* " + strings.Repeat("a", 1100) + " */);", "dynamic process handed out"},
		{"f(/* " + strings.Repeat("a", 1100) + " */ process);", "dynamic process handed out"},
		{"process // " + strings.Repeat("a", 1100) + "\n.env.FOO;", "dynamic process handed out"},
		{"const p = process; p /* " + strings.Repeat("a", 1100) + " */ [k];", "dynamic p handed out"},
		{"let K = \"A\"; for(;;){ break\n[K] = [\"B\"] } process.env[K];", "dynamic K"},
		{"let K = \"A\"; for(;;){ continue\n[K] = [\"B\"] } process.env[K];", "dynamic K"},
		{"let K = \"A\"; debugger\n[K] = [\"B\"]; process.env[K];", "dynamic K"},
		{"tag`${process}`;", "dynamic process handed out"},
		{"x = `${a, process}`;", "dynamic process handed out"},
		{"f(await [process]);", "dynamic process handed out"},
		{"f(typeof [process]);", "dynamic process handed out"},
		{"f(new [process]);", "dynamic process handed out"},
		{"f(`process`);", "dynamic `process` handed out"},
		{"x = `//` //\nprocess;", "dynamic process handed out"},
		{`import * as p from "node:process"; g(p?.default);`, "dynamic p handed out"},
		{"o" + strings.Repeat(".a1", 120) + ".env.FOO;", "name FOO"},
		{"let K = \"A\"; process.env[K]; x = a" + strings.Repeat(".a", 200) + "...K;", "dynamic K"},
		// An alias named like a process, which no rule hands out by name.
		{`const nodeProcess = process; f(nodeProcess);`, "dynamic nodeProcess handed out"},
		{`const Process = process; f(Process);`, "dynamic Process handed out"},
		{`const currentProcess = process; f(currentProcess);`, "dynamic currentProcess handed out"},
		{`const myProcess = globalThis.process; f(myProcess);`, "dynamic myProcess handed out"},
		{`var anyProcess = process; g(anyProcess);`, "dynamic anyProcess handed out"},
		{`var freeProcess = moduleExports && freeGlobal.process; g(freeProcess);`, "dynamic freeProcess handed out"},
		// A line comment that starts out of reach.
		{"f(// " + strings.Repeat("c", 1100) + "\nprocess);", "dynamic process handed out"},
		{"x = 1 // " + strings.Repeat("c", 1100) + " the\nprocess;", "dynamic process handed out"},
		// Each JavaScript line end, so a name after one is not prose.
		{"function f() { return process\ry }", "dynamic process handed out"},
		{"function f() { return process y }", "dynamic process handed out"},
		{"function f() { return process y }", "dynamic process handed out"},
		{"x = 1 // the f(process);", "dynamic process handed out"},
		{"x = 1 //\rf(process.on(\"exit\", g));", "dynamic process handed out"},
		{"const {A, // c\u2028B_X} = process.env;", "name B_X"},
		{"const {A, // c\u2029B_Y} = process.env;", "name B_Y"},
		// Each string escape that may spell process or a name.
		{`const RESOURCE = "\x70rocess";`, `dynamic "process" handed out`},
		{`const RESOURCE = "pr\157cess";`, `dynamic "process" handed out`},
		{`const RESOURCE = "\160\162\157\143\145\163\163";`, `dynamic "process" handed out`},
		{`const RESOURCE = "\pro\c\e\s\s";`, `dynamic "process" handed out`},
		{`const RESOURCE = "pro\u{0063}ess";`, `dynamic "process" handed out`},
		{"const RESOURCE = \"pro\\\ncess\";", `dynamic "process" handed out`},
		{"const RESOURCE = \"pro\\\r\ncess\";", `dynamic "process" handed out`},
		{"const RESOURCE = \"pro\\\rcess\";", `dynamic "process" handed out`},
		{"const RESOURCE = \"pro\\ cess\";", `dynamic "process" handed out`},
		{`const RESOURCE = "node\x3aprocess";`, `dynamic "node:process" handed out`},
		{`f(require("\x70rocess"));`, `dynamic require("process") handed out`},
		{`f(globalThis["\x70rocess"]);`, `dynamic globalThis["process"] handed out`},
		{`process.env["ESC_\x41"];`, "name ESC_A"},
		{`process.env["ESC_\102"];`, "name ESC_B"},
		{`process.env["A_\61"];`, "name A_1"},
		{`process.env["ESC_\C"];`, "name ESC_C"},
		{"process.env[\"ESC_\\\nD\"];", "name ESC_D"},
		{`const KEY = "A_\x42"; process.env[KEY];`, "name A_B"},
		{`const RESOURCE = "\x5cprocess";`, `!dynamic "process" handed out`},
		{`const RESOURCE = "\\u0070rocess";`, `!dynamic "process" handed out`},
		{`process.env["ESC_\x2e"];`, `dynamic "ESC_\x2e"`},
		// A method that returns process, read as process at its closing paren.
		{`f(process.valueOf());`, "dynamic process handed out"},
		{`const p = process.valueOf(); p.env[k];`, "dynamic k"},
		{`f(process.on("exit", () => {}));`, "dynamic process handed out"},
		{`x = process.addListener("a", f).prependListener("b", g);`, "dynamic process handed out"},
		{`process.once("x", f).off("y", g)[k];`, "dynamic process handed out"},
		{`process.setMaxListeners(0).env.CHAINED_NAME;`, "name CHAINED_NAME"},
		{`f(process.on("exit", "` + strings.Repeat("a", 400) + `"));`, "dynamic process handed out"},
		{`f(process.on("exit", f`, "dynamic process handed out"},
		{`f(process.on("exit", /x/));`, "dynamic process handed out"},
		{"f(process.on(\"exit\", `${g}`));", "dynamic process handed out"},
		{`process.on("exit", () => f()).setMaxListeners(1);`, "!dynamic process handed out"},
		{`f(process.uptime("x"));`, "!dynamic process handed out"},
		{`y = process.on("x", "a)");`, "dynamic process handed out"},
		{`process.on("x", a / b);`, "dynamic process handed out"},
		{"process.on(\"x\", `a`);", "dynamic process handed out"},
		{`process.on("x", ` + strings.Repeat("a, ", 120) + `g);`, "dynamic process handed out"},
		// Code that a string, or a timer argument not plainly a function, may run.
		{`eval(s);`, "dynamic eval(...)"},
		{`(0, eval)(s);`, "dynamic eval(...)"},
		{`Function("return process")();`, "dynamic Function(...)"},
		{`new Function("a", s);`, "dynamic Function(...)"},
		{`vm.runInThisContext(s);`, "dynamic runInThisContext(...)"},
		{`vm.runInNewContext(s, {});`, "dynamic runInNewContext(...)"},
		{`new vm.Script(s);`, "dynamic Script(...)"},
		{`vm.compileFunction(s);`, "dynamic compileFunction(...)"},
		{`setTimeout("process.env.X", 1);`, "dynamic setTimeout(...)"},
		{`setTimeout(handler, 1);`, "dynamic setTimeout(...)"},
		{`setInterval(s, 1);`, "dynamic setInterval(...)"},
		{`setImmediate(cb);`, "dynamic setImmediate(...)"},
		{`setTimeout(() => f(), 1);`, "!dynamic setTimeout(...)"},
		{`setTimeout(async function () {}, 1);`, "!dynamic setTimeout(...)"},
		{`setTimeout(x => x, 1);`, "!dynamic setTimeout(...)"},
		{`setTimeout((a, b) => a, 1);`, "!dynamic setTimeout(...)"},
		{`x.evaluate(s); myFunction(s); isFunction(f); Scripts(s);`, "!dynamic eval(...)"},
		{`myeval(s); isFunction(f);`, "!dynamic eval(...)"},
		{`myeval(s); isFunction(f);`, "!dynamic Function(...)"},
		// An eval-like even when aliased, a function's constructor, vm, and
		// an import of no literal.
		{`const F = Function; F(s)();`, "dynamic Function(...)"},
		{`const {runInThisContext: r} = vm; r(s);`, "dynamic runInThisContext(...)"},
		{`const S = vm.Script;`, "dynamic Script(...)"},
		{`const c = vm.compileFunction;`, "dynamic compileFunction(...)"},
		{`new vm.SourceTextModule(s);`, "dynamic SourceTextModule(...)"},
		{`[].filter.constructor(s)();`, "dynamic constructor(...)"},
		{`const C = [].filter.constructor;`, "dynamic constructor(...)"},
		{`x["constructor"](s);`, "dynamic constructor(...)"},
		{`require("vm");`, "dynamic vm(...)"},
		{`require("node:vm");`, "dynamic vm(...)"},
		{`await import(x);`, "dynamic import(...)"},
		{`import("a" + b);`, "dynamic import(...)"},
		{`import("./chunk.js"); x.import(y);`, "!dynamic import(...)"},
		{`import("\x2e/a.js");`, "dynamic import(...)"},
		{"import(`./a.js`);", "dynamic import(...)"},
		{`class A { constructor(x) {} } if (x.constructor === y) {}`, "!dynamic constructor(...)"},
		// A line continuation joins lines only inside a string.
		{"f(a, // c \\\nprocess);", "dynamic process handed out"},
		{"f(a, /* \\\n*/ process);", "dynamic process handed out"},
		{"const {A, // \\\nB_X} = process.env;", "name B_X"},
		{"f(a, `\\\nprocess`);", "dynamic `process` handed out"},
		{"process.env['A\\\nB'];", "name AB"},
		{"x = \"\\\"\"; const {A, // \\\nB_X} = process.env;", "name B_X"},
		{"x = \"a\"; const {A, // \\\nB_X} = process.env;", "name B_X"},
		{"x = /* it's */ 1; const {A, // \\\nB_X} = process.env;", "name B_X"},
		{"process.env[\"A_\\\\\nB\"];", "!name A_B"},
		{"f(a, // it's \\\nprocess);", "dynamic process handed out"},
		{"x = /\"/; // \\\ny;\nconst {A, // \\\nB_X} = process.env;", "name B_X"},
		{"f(a, // " + strings.Repeat("c", 1100) + " \"\\\nprocess);", "dynamic process handed out"},
		{"x = 1\n" + strings.Repeat("// c\n", 300) + "[process].map(f);", "dynamic process handed out"},
		// A member of process that the bundles do not use may hand it out.
		{`process.get = function (a) { return this[a]; }; process.get("env")[k];`, "dynamic process handed out"},
		{`process.report.getReport().environmentVariables[k];`, "dynamic process handed out"},
		{`Object.prototype.x = function () { return this["e"+"nv"]; }; process.x()[k];`, "dynamic process handed out"},
		{`f(process.on?.("x", g));`, "dynamic process handed out"},
		{`f(process?.valueOf?.());`, "dynamic process handed out"},
		{`f(process["on"]("x", g));`, "dynamic process handed out"},
		{"f(process[`on`](\"x\", g));", "dynamic process handed out"},
		{"f(process.valueOf``);", "dynamic process handed out"},
		{`f((process.valueOf)());`, "dynamic process handed out"},
		{`f(process.getBuiltinModule(m));`, "dynamic process handed out"},
		{`f(process.cwdé());`, "dynamic process handed out"},
		{`const p = process; p.get("env")[k];`, "dynamic p handed out"},
		{`process.on = () => {}; if (process.on !== f || process.on == g || process.cwd == h) {} f(process.uptime(), process.getBuiltinModule("fs"));`, "!dynamic process handed out"},
		{"x = `the process.${y}`; y = \"end the process.\";", "!dynamic process handed out"},
		{`const proc = process; f(item.proc.toLowerCase());`, "!dynamic item.proc handed out"},
		{`x = globalThis.fetch(u);`, "!dynamic globalThis handed out"},
		{`process?.(a);`, "dynamic process handed out"},
		{`process?.on("x", f);`, "dynamic process handed out"},
		{`process.valueOf(); process.addListener("x", () => f());`, "!dynamic process handed out"},
		// A name that goes on past ASCII is no name.
		{`process.env.Aé;`, "dynamic process.env[...]"},
		{`process.env.A\u00e9;`, "!name A"},
		{"process.env.FOO\u200d;", "dynamic process.env[...]"},
		{`process.env.Aé;`, "!name A"},
		// Every constructor token, but a class constructor definition, a read
		// of .name and a comparison.
		{`[].filter.constructor.call(null, s)();`, "dynamic constructor(...)"},
		{`const {constructor: F} = [].filter;`, "dynamic constructor(...)"},
		{`const {constructor} = [].filter;`, "dynamic constructor(...)"},
		{`const {["constructor"]: F} = [].filter;`, "dynamic constructor(...)"},
		{`F = Reflect.get([].filter, "constructor");`, "dynamic constructor(...)"},
		{"F = x[`constructor`];", "dynamic constructor(...)"},
		{`x.constructor?.(s);`, "dynamic constructor(...)"},
		{`x.constructor/**/(s);`, "dynamic constructor(...)"},
		{`x.constructor.constructor(s);`, "dynamic constructor(...)"},
		{`constructor(s); constructor(a) + {};`, "dynamic constructor(...)"},
		{`x.constructor(a) {}`, "dynamic constructor(...)"},
		{"x.constructor/*" + strings.Repeat("c", 1100) + "*/.name;", "dynamic constructor(...)"},
		{`x = y.constructor\u006e; z = myconstructor;`, "!dynamic constructor(...)"},
		{`x = "\x63onstructor";`, "dynamic constructor(...)"},
		{`class A extends B { constructor(a = "x", {b} = {}) { super(a) } }`, "!dynamic constructor(...)"},
		{`if (x.constructor.name || x?.constructor?.name || x.constructor !== y || "constructor" === k || k === "constructor") {}`, "!dynamic constructor(...)"},
		{`switch (k) { case "constructor": }`, "!dynamic constructor(...)"},
		// A comment too long to skip after the dot hides the member.
		{"x = process./*" + strings.Repeat("c", 1100) + "*/mainModule;", "dynamic process handed out"},
		{"p = process; x = p?./*" + strings.Repeat("c", 1100) + "*/mainModule;", "dynamic p handed out"},
		{"x = process.\n//" + strings.Repeat("c", 1100) + "\nmainModule;", "dynamic process handed out"},
		{`import/**/(x);`, "dynamic import(...)"},
		{"import/*" + strings.Repeat("c", 1100) + "*/(\"./a.js\");", "dynamic import(...)"},
		{`import /* c */ x from "./a.js"; import/**/("./b.js");`, "!dynamic import(...)"},
		// A line continuation on a line that the lexer cannot read.
		{"var r = /\"/; var p = require(\"pro\\\ncess\");", `dynamic \<newline>`},
		{"var r = /'/; var p = 'pro\\\ncess';", `dynamic \<newline>`},
		{"var t = `\n\"`; var p = require(\"pro\\\ncess\");", `dynamic \<newline>`},
		{"a = `${\"x\"}`; var p = \"pro\\\ncess\";", `dynamic \<newline>`},
		{"a = \"x\u2028\"; var p = require(\"pro\\\ncess\");", `dynamic \<newline>`},
		{"a = \"x\u2029\"; var p = require(\"pro\\\ncess\");", `dynamic \<newline>`},
		{"/* a\n*/ var p = require(\"pro\\\ncess\");", `dynamic \<newline>`},
		{"x = \"\\u0050\\u0041\\u0054\\u0048\"; y = `\\\n`;", `dynamic \<newline>`},
		{"var s = \"" + strings.Repeat("a", 1100) + "\"; var p = require(\"pro\\\ncess\");", `dynamic \<newline>`},
		{"x = \"pro\\\ncess\"; y = \"a\\\nb\\\nc\"; f(a, // c /\\\nprocess);", `!dynamic \<newline>`},
		// Node's own members of process, and prose after a word that is no keyword.
		{`x = process.send;`, "dynamic process handed out"},
		{`x = process.browser.y;`, "dynamic process handed out"},
		{`x = typeof process.This;`, "dynamic process handed out"},
		{`x = 1 process.As;`, "dynamic process handed out"},
		{`x = "end" + process.Please;`, "dynamic process handed out"},
		{"x = \"a process. This\"; y = \"a\tprocess. Support\";", "!dynamic process handed out"},
		// A listener or a member set to a function that may get process as this.
		{`process.on("exit", function () { this.x() });`, "dynamic process handed out"},
		{`process.prependListener("exit", handler);`, "dynamic process handed out"},
		{`process.on("exit", function () { return a / b });`, "dynamic process handed out"},
		{`process.on("exit", function () { f("}") }, ` + strings.Repeat("a, ", 100) + `);`, "dynamic process handed out"},
		{`process.once("x", h.bind(null)).on("y", () => f({b: 1}, "a}")).on("z", () => { "this"; thisArg(); athis() });`, "!dynamic process handed out"},
		{`process.cwd = function () { return this.y };`, "dynamic process handed out"},
		{`process.emit = processEmit;`, "dynamic process handed out"},
		{`process.kill = f;`, "dynamic process handed out"},
		{`process.on("x", () => f()).env.HOME;`, "dynamic process handed out"},
		{`process?.on("x", () => f());`, "dynamic process handed out"},
		{`process.on("x", () => g(/[)]/));`, "dynamic process handed out"},
		{`process.on("x", function () { return /}/.test(y) || this.z; });`, "dynamic process handed out"},
		{`process.foo = function () { return /}/.test(y) || this.z; };`, "dynamic process handed out"},
		{`process.on("x", function () { if (a) { f(); } return this; });`, "dynamic process handed out"},
		{`process.on("x", function () { f("}"); this.x });`, "dynamic process handed out"},
		{`process.on(e(a, b), () => f()).on("x", () => f(), g);`, "!dynamic process handed out"},
		{"t = `\n\"${\"pro\\\ncess\"}`;", `dynamic \<newline>`},
		{"process.cwd = function () { " + strings.Repeat("f(); ", 80) + "};", "dynamic process handed out"},
		{"process.cwd = function () { `${a}` };", "dynamic process handed out"},
		{"process.title = \"x\"; process.foo = -1; process.exit = (c) => c; process.exitCode = 1\n/* c */ x = 2; process.on(\"x\", null\n); [process.argv[0]] = a; f(process.cwd = 0); a[process.cwd = 0] = 1; process.title = 0, process.exitCode = 1; a[process.pid] = {}; ({ b = process.execPath, c } = o); process.title = void 0; a()[process.pid] = 1; [process.argv.length] = a; [a = f(process.pid) + 1] = y; process.exitCode = true; process.title = 'x'; process.exitCode = () => f(a) + b;", "!dynamic process handed out"},
		// A write that puts a getter or method on a prototype that process reads.
		{`Object.prototype.x = 1;`, "dynamic prototype written"},
		{`Object.prototype["x"] = f;`, "dynamic prototype written"},
		{`Object.defineProperty(Object.prototype, "x", {get() {}});`, "dynamic prototype written"},
		{`Reflect.defineProperties(Object.prototype, d);`, "dynamic prototype written"},
		{`Object.assign(Object.prototype, d);`, "dynamic prototype written"},
		{`o.__defineGetter__("x", g);`, "dynamic prototype written"},
		{`Object.prototype.hasOwnProperty.call(a, b); ReflectionObject.prototype.x = f; if (Object.prototype.x == y) {} Object.getPrototypeOf(x) === y;`, "!dynamic prototype written"},
		{"Array.prototype.includes = f; Object.defineProperty(Array.prototype, \"flat\", d); Function.prototype.toString = g; String.prototype.trim ||= h; const ap = Array.prototype; ap.find = f; for (const x of a); let y; for (y in o); [a.b] = c;", "!dynamic prototype written"},
		// A module load of anything but one plain string literal.
		{`require("pro" + "cess");`, "dynamic require(...)"},
		{`module.require(x);`, "dynamic require(...)"},
		{`__require(x);`, "dynamic require(...)"},
		{`Module._load(x);`, "dynamic require(...)"},
		{"require(`fs`);", "dynamic require(...)"},
		{`require("\x76m");`, "dynamic require(...)"},
		{`createRequire(u)(x);`, "dynamic require(...)"},
		{`createRequire(import.meta.url) /* c */ ("a" + b);`, "dynamic require(...)"},
		{"createRequire(" + strings.Repeat("a, ", 120) + ");", "dynamic require(...)"},
		{"require(\"fs\"); __require('x'); require.resolve(\"y\"); typeof require; function require(id) {} x = require$1; // require the x", "!dynamic require(...)"},
		// An import of data:, file: or an absolute path, _compile, inspector and worker_threads.
		{`import("data:text/javascript,1");`, "dynamic import(...)"},
		{`import("file:///x.mjs");`, "dynamic import(...)"},
		{`import("/tmp/x.mjs");`, "dynamic import(...)"},
		{`import("lodash/fp"); import("node:fs"); import("../a.js");`, "!dynamic import(...)"},
		{`m._compile(c, f);`, "dynamic _compile(...)"},
		{`require("inspector");`, "dynamic inspector(...)"},
		{`require("node:worker_threads");`, "dynamic worker_threads(...)"},
		{`Object.prototype.toString.call(x); X.prototype.y = f; X.prototype[k] = f; d.__proto__ = b; f(Object.prototype);`, "!dynamic prototype written"},
		{"x = require.resolve; require\n(\"x\");", "dynamic require(...)"},
	} {
		var got []string
		for _, entry := range ParseBundleEnv(tc.src) {
			got = append(got, entry.Kind+" "+entry.Key)
		}
		if absent, ok := strings.CutPrefix(tc.want, "!"); ok == slices.Contains(got, absent) {
			t.Errorf("ParseBundleEnv(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
	// Only a known-good form escapes: each of these yields its entry.
	for _, tc := range []struct {
		want string
		srcs []string
	}{
		{"require(...)", []string{`require?.("x")`, `require/**/("x")`, `require.call(null, "x")`, `require.apply(null, ["x"])`, `module.require.call(m, "x")`, `__require?.("x")`, `require["call"](null, "x")`, `typeof require(x)`, "typeof\u00a0require\ufeff(x)", `typeof require /* c */ (x)`}},
		{"process[...]", []string{"process\u00a0[k]", "process\ufeff[k]", "process\u3000[k]", "process\v[k]", "process\u2000[k]", "process\u2001[k]", "process\u2002[k]", "process\u2003[k]", "process\u2004[k]", "process\u2005[k]", "process\u2006[k]", "process\u2007[k]", "process\u2008[k]", "process\u2009[k]", "process\u200a[k]", "process\u202f[k]", "process\u1680[k]", "process\u205f[k]", "x = process\f[k]"}},
		{"require(...)", []string{`Reflect.apply(require, null, ["x"])`, `require("module")._load?.("x")`, `require("module").createRequire(u)?.("x")`, "require\n?.(\"x\" + y)", `f(require, "x")`, "y = require\nx = 1"}},
		{"process handed out", []string{`process.argv = function () {}; process.argv()`, `process.execPath()`, `process.cwd &&= function () {}`, `process.cwd ??= f`, `[process.cwd] = [f]`, `[a, process.cwd] = [0, f]`, `({a: process.cwd} = {a: f})`, `process.argv()`, `[...process.cwd] = [f]`, `[process.cwd, a] = [f]`, `[process.cwd, "]"] = [f]`, `[process.cwd, a = () => { b; c }] = [f]`, `[process.cwd, a = f(b) + 1] = [f]`}},
		{"process handed out", []string{`for (process.title in o);`, `;process.exitCode = x`, `process.exitCode = f.bind(a, b)`, `process.exitCode = () => a / b;`, "process.exitCode = () => `x`;", `process.exitCode = () => {} + x;`, `process.exitCode = () => f(a, this)`, `process.exitCode++`, `process.exitCode = a, 1`, `process.exitCode = 1 + a`, "process.exitCode = () => f(\"" + strings.Repeat("a", 400) + "\");"}},
		{"process handed out", []string{`for (process.cwd of [f]);`, `process.cwd = 0 || function () {}`, `process.cwd = 1 ? f : 0`, `process.cwd = new Proxy(f, h)`, `process.cwd = [f][0]`, `process.cwd = "x" && f`, `process.cwd = void 0 ?? f`, `process.exitCode = code`, `[process.cwd = 0, x] = [f]`, `({a: process.cwd = 0} = {a: f})`, `for ([process.cwd = 0] of [[f]]);`}},
		{"process handed out", []string{"process.cwd = undefined\n?? f", "process.cwd = null\n|| f", "process.cwd = 1\n[0];", "process.cwd = \"a\"\n.concat(f);", "process.cwd = () => 0\n|| f;", "process.cwd = 0\nin f;", "process.on(\"exit\", h.bind(h)\n|| f)", "process.cwd\u00a0= 0\u3000|| f;"}},
		{"process handed out", []string{"process.cwd = 0\n&& f", "c ? process.cwd = 0\n: f", "process.cwd = f.bind(f)\n(g);", "process.cwd = 0\n, f;", "process.cwd = 0\n+ f;", "process.cwd = 0\n- f;", "process.cwd = 0\n* f;", "process.cwd = 0\n/ f;", "process.cwd = 0\n% f;", "process.cwd = 0\n< f;", "process.cwd = 0\n> f;", "process.cwd = 0\n== f;", "process.cwd = 0\n^ f;", "process.cwd = f.bind(f)\n`x`;", "process.cwd = 0\ninstanceof f;", "process.cwd = 0\n/* c */ || f;"}},
		{"process handed out", []string{`process.on("exit", null || f)`, `process.on("exit", [f][0])`, `process.on("exit", {f() {}}.f)`, `process.on("exit", new Proxy(f, h))`, `process.on("x", async function () {})`, `process.on("y", () => this)`, `process.on("x", this.f.bind(this))`}},
		{"prototype written", []string{`require("events").prototype.on = f`, `Object.prototype.getuid ||= f`, `({}).__proto__.getuid = f`, `Object["prototype"].getuid = f`, `Object.getPrototypeOf({}).getuid = f`, `require("events").EventEmitter.prototype.emit = f`, `X.prototype.emit = f; Y.prototype["on"] = g`}},
		// Through an alias, Reflect, a loop or pattern target, and a key that
		// process or a spawn reads of any built-in prototype.
		{"prototype written", []string{`const op = Object.prototype; op.shell = "/bin/sh"`, `const a = Object.prototype, b = a; b.x = 1`, `let p; p = Object.prototype; p["x"] = 1`, `const {prototype: p} = Object; p.x = 1`, `Array.prototype.shell = "/bin/sh"`, `Array.prototype[0] = "-r"`, `globalThis.Array.prototype.env = e`, `Uint8Array.prototype.then = f`, `x.constructor.prototype.y = 1`, `const p = Object.getPrototypeOf({}); p.x = 1`, `const p = ({}).__proto__; p.x = 1`}},
		{"prototype written", []string{`Reflect.set(Object.prototype, "shell", "/bin/sh")`, `const op = Object.prototype; Reflect.set(op, "x", 1)`, `Reflect.set(Array.prototype, k, 1)`, `Reflect.deleteProperty(Array.prototype, "shell")`, `Object.assign(Array.prototype, {shell: "/bin/sh"})`, `const ap = Array.prototype; Object.assign(ap, s)`, `Object.defineProperties(String.prototype, {env: {value: 1}})`, `Object.setPrototypeOf(Array.prototype, p)`, `const op = Object.prototype; op.__defineSetter__("x", f)`, `[Object.prototype.shell] = ["/bin/sh"]`, `for (Object.prototype.shell of ["/bin/sh"]);`, `for (Array.prototype.cwd in o);`, `delete Array.prototype.env`, `Array.prototype[k] = 1`, `Object.assign(Array.prototype, {[k]: 1})`}},
		{"prototype written", []string{`function f(p) { p.shell = 1 } f(Object.prototype)`, `const op = Object.prototype; const g = (a, p) => { p[k] = 1 }; g(0, op)`, `function h(p) { Reflect.set(p, "x", 1) } h(Object.getPrototypeOf({}))`}},
		{"prototype written", []string{`const E = require("events").EventEmitter.prototype, emit = E.emit;`, `Object.defineProperty(util.EventEmitter.prototype, "x", d)`, `require("events").prototype.x = f`, `Object.getPrototypeOf(p).x = f`, `a.__proto__.x = f`, "y = Object.getPrototypeOf(`p`)", `X.prototype.__proto__ = y`, `Object.assign(require("events").prototype, m)`}},
		{"constructor(...)", []string{`[].filter["constr"+"uctor"]`, "[].filter[`constr${\"\"}uctor`]", `F = fns.find(d => d.name === "Fun"+"ction")`, `Object.getOwnPropertyDescriptors(Object.getPrototypeOf(() => 0))`, `"constr" + x`, `"Func" + x`, "`constr${x}`", "`${x}uctor`", `Object.getPrototypeOf(function* () {})`}},
		{"inspector(...)", []string{`require("node:inspector/promises")`, `require("inspector/promises")`, `await import("node:inspector/promises")`}},
		{"registerHooks(...)", []string{`require("module").registerHooks({})`}},
		{"register(...)", []string{`require("module").register("data:x")`, `Module.register(u)`}},
		{"\\<newline>", []string{"/*\n\" */ import p from \"pro\\\ncess\";", "/*\nx = \"pro\\\ncess\";", "g(\"a\", /* \\\n*/ b);", "x = \"*/ a\\\nb\";", "/* " + strings.Repeat("a", 20) + "\nx = \"a\\\nb\";"}},
	} {
		for _, src := range tc.srcs {
			if got := ParseBundleEnv(src); !slices.ContainsFunc(got, func(e EnvInventoryEntry) bool { return e.Kind == "dynamic" && e.Key == tc.want }) {
				t.Errorf("ParseBundleEnv(%q) = %v, want dynamic %q", src, got, tc.want)
			}
		}
	}
	for _, src := range []string{`if (typeof process.env === "object") {}`, `x = "put it in your .env file";`, `x = process["argv"];`, `const d = env.notAnEnvName;`, `const j = processEnv.ProcessEnvName;`, "typeof // c\n process.env;", `x = "spawn the process, then exit";`, `x = { process: 1 }; if (process) {}`, `class C { #process; }`, `x = process === y && q[process.pid];`, `if (x === "process" || "process" == x) {} switch (x) { case "process": }`, `import process2 from "node:process"; x = process2.argv;`, `x = obj.process(a); this.process = null;`, "process.title = 1\n"} {
		if got := ParseBundleEnv(src); len(got) != 0 {
			t.Errorf("ParseBundleEnv(%q) = %v, want no entries", src, got)
		}
	}
	// Each use counts, so a new use behind a dynamic key, or a continuation
	// line again, changes its entry.
	// A copy of the same file, as a bundle repeats a chunk, does not.
	uses := "t = `\\\n`; " + `a = process.env; const {env: c} = process; process[k]; for (k in process.env); Object.keys(process.env); process.env[x.y]; getEnv(` + "`${k}`" + `); p = process; p[k]; process.env.has(n); `
	var counts []string
	for _, entry := range ParseBundleEnv(uses + envFileSeparator + uses + envFileSeparator + strings.ReplaceAll(uses, "; ", "; again; ") + envFileSeparator + "more; " + strings.ReplaceAll(uses, "; ", "; more; ")) {
		counts = append(counts, fmt.Sprint(entry.Key, " ", entry.Count))
	}
	if want := "= process.env ; 3,Object.keys(process.env) 3,\\<newline> 5,getEnv(`${k}`) 3,in process.env 3,p[...] 3,process handed out 3,process.env.has 3,process[...] 3,x.y 3,{env} = process 3"; strings.Join(counts, ",") != want {
		t.Errorf("ParseBundleEnv() counts = %q, want %q", counts, want)
	}
	// The same unsure continuation line at a new place counts again.
	line := "a = 1 / 2 + \"x\\\ny\";\n"
	if one, two := ParseBundleEnv(line), ParseBundleEnv(line+"f(1);\n"+line); len(one) != 1 || len(two) != 1 || two[0].Count <= one[0].Count {
		t.Errorf("ParseBundleEnv() = %v then %v, want more uses", one, two)
	}
	// envFindAll finds what a search of the whole text finds, with each
	// part apart, run together, or in one statement or list, as minified.
	parts := []string{"eval(x)", "y = __require;", "import(y)q", strings.Repeat("w", 127), `"constr" + "uctor"`, strings.Repeat("w;", 64), "`${" + strings.Repeat("w", 200) + "}uctor`", strings.Repeat(" ", 300), "x = Object.defineProperty(\n" + strings.Repeat(" ", 12) + "Object.prototype, d)", "Object.getPrototypeOf(async (" + strings.Repeat("a, ", 30) + ") => 0)", `require("vm")q`, "module\n.register(u)", strings.Repeat("w", 127), "Object.prototype.x = 1;", `a["prototype"].b = 1`, strings.Repeat(" ", 300), "x.__proto__.y = 1", `a + "uctor"`, `a + 'uctor'`, "a + `uctor`", `a + "ction"`, `a + 'ction'`, "a + `ction`", "`${a}ction`", `x = "vm"`, `x = 'vm'`, "x = `vm`", `x = "node:vm"`, `x = "inspector"`, `x = "worker_threads"`, "x = a.retri" + "eval," + strings.Repeat("b", 251) + "require(y)", "getPrototypeOf((a,b)=>0)", "Object.getPrototypeOf(async(a;b,c)=>0)", `require("vm/a;b,c")`, `"node:inspector/x,y;"`, "`worker_threads/;`"}
	for _, sep := range []string{strings.Repeat(" ", 130), "", ";", ",", "\n"} {
		text := strings.Join(parts, sep)
		if got, want := fmt.Sprint(envFindAll(envEvalRE, text, envEvalPieces), envFindAll(envProtoRE, text, envProtoPieces)), fmt.Sprint(envEvalRE.FindAllStringSubmatchIndex(text, -1), envProtoRE.FindAllStringSubmatchIndex(text, -1)); got != want {
			t.Errorf("envFindAll(%q) = %s, want %s", sep, got, want)
		}
	}
}

// TestParseBundleEnvAliases reads process.env through a variable that any
// binding or assignment gives it, at each use that scopes resolve to it, and
// through a helper, whose parameter is the key of a read or a presence check,
// at each call by its variable or name. A use with no place, a hidden key or a
// file that does not parse is dynamic, shown with its count.
func TestParseBundleEnvAliases(t *testing.T) {
	t.Parallel()

	far := strings.Repeat("work();\n", 40)
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"function f() { const vars = process.env;\n" + far + "leak(vars.FAR_DOT); }", []string{"name FAR_DOT"}},
		{"let environment; environment = process.env;\n" + far + `x = environment["FAR_BRACKET"]; y = environment[k];`, []string{"name FAR_BRACKET", "dynamic k 1"}},
		{"var t = process.env\n" + far + `y = t?.["FAR_OPT"]; z = {...t}; z.SPREAD_COPY;`, []string{"name FAR_OPT", "name SPREAD_COPY"}},
		{"let a = 1, opts = process.env, b;\n" + far + "spawn(c, { env: opts }); o.opts.NOT_READ;", []string{"dynamic : opts } 1", "dynamic env: opts 1"}},
		{"function g(opts = process.env) {\n" + far + "return opts.DEFAULT_PARAM; }", []string{"name DEFAULT_PARAM"}},
		{"{ const vars = process.env; }\n" + far + "x = vars.AFTER_BLOCK;", nil},
		{"vars = process.env;" + envFileSeparator + "x = vars.OTHER_FILE;", nil},
		{envFileSeparator + "vars = process.env;" + envFileSeparator + "x = vars.AFTER_EMPTY_FILE;", nil},
		{"this.opts = process.env; o = config.env;\n" + far + "x = opts.NOT_ALIAS + o.NOT_ALIAS;", []string{"dynamic config.env 1"}},
		{"var vars = process.env; vars.BEFORE_REBIND;\n" + far + "var vars = {}; vars.AFTER_REBIND;", []string{"name AFTER_REBIND", "name BEFORE_REBIND"}},
		{"let e = process.env; if (c) e = other; x = { e: 1 };\n" + far + "e.AFTER_ASSIGN;", []string{"name AFTER_ASSIGN"}},
		{"{ const v = process.env; x = \"v.IN_STRING\"; // v.IN_COMMENT\n w /* } v.IN_BLOCK */; y = /[/}]v.IN_REGEX/; z = `v.IN_TEXT ${v.IN_PLACEHOLDER}`;\n" + far + "v.LAST }", []string{"name IN_PLACEHOLDER", "name LAST"}},
		{"function s(e,t){const l=process.env,n=e.map((e=>{const l=String(e).trim();return l.length>0?l:t.f}));return{n,level:l.SHADOWED}}", []string{"name SHADOWED"}},
		{"function f() { const vars = process.env; const g = () => { let vars = { a: 1 }; return vars.a; };\n" + far + "return [g(), vars.AFTER_SHADOW]; }", []string{"name AFTER_SHADOW"}},
		{"function f(e){let t=e.v;t||(t=process.env);" + far + "return t.IN_PARENS}", []string{"name IN_PARENS", "dynamic ; t | 1"}},
		{"function g(o){let s=o.v; if (!s) { s = process.env }\n" + far + "return s.IN_BLOCK}", []string{"name IN_BLOCK", "dynamic ! s ) 1"}},
		{"function h(){ { var w = process.env }\n" + far + "return w.IN_VAR_BLOCK } const k = () => (q = process.env); x = q.IN_ARROW;", []string{"name IN_ARROW", "name IN_VAR_BLOCK"}},
		{"const c = x ? process.env : {}, m = (0, process.env), a1 = y || process.env, a2 = a1; function hh() { return hv.HOISTED }\n" + far + "c.TERNARY; m.COMMA; a2.CHAIN; var hv = process.env;", []string{"name CHAIN", "name COMMA", "name HOISTED", "name TERNARY"}},
		{"const t = \"LOWER_BOUND\", K = `TEMPLATE_BOUND`; e = process.env;\n" + far + "process.env[t]; e[K]; for (const t of q) process.env[t];", []string{"name LOWER_BOUND", "name TEMPLATE_BOUND", "dynamic t 1"}},
		{"var of = process.env; for (const x of of) {}", []string{"dynamic unsure place of 1"}},
		{"function get(key) { return process.env[key]; }\n" + far + "get(\"HELPER_FAR\"); get(other); const K = \"HELPER_CONST\"; get(K); get(`TPL_${x}_END`); get(/x/); get(\"A\\\\B\"); get(String.raw`TAGGED`); get(\"with-dash\"); function a() { const L = `SCOPED_TPL`; get(L); }", []string{"name HELPER_CONST", "name HELPER_FAR", "name SCOPED_TPL", "name with-dash", "family TPL_*_END", "dynamic \"A\\\\B\" 1", "dynamic String.raw`TAGGED` 1", "dynamic get(...) 1", "dynamic key 1", "dynamic other 1"}},
		{"const vars = process.env; const read = (name) => vars?.[name], id = (name) => name, other = function () { return process.env[name]; };\n" + far + "read(\"ARROW_NAME\"); id(\"NOT_A_KEY\"); other(\"NOT_A_KEY\");", []string{"name ARROW_NAME", "dynamic name 2"}},
		{"const fetchIt = async (k) => process.env[k];\n" + far + "fetchIt(\"ASYNC_NAME\"); p.catch(\"NOT_A_KEY\"); try {} catch (k) { process.env[k]; }", []string{"name ASYNC_NAME", "dynamic k 2"}},
		{"class C { lookup(k) { return process.env[k]; } }\n" + far + "c.lookup(\"METHOD_NAME\"); (0, m.lookup)(\"IMPORTED_NAME\"); (0,m.n.lookup)(v.w); c.lookup(o.k); f(lookup)(\"NOT_A_KEY\"); xs.map(function (k) { return process.env[k]; }); g()(\"NOT_A_KEY\");", []string{"name IMPORTED_NAME", "name METHOD_NAME", "dynamic k 2", "dynamic o.k 1", "dynamic v.w 1"}},
		{"o = { fetch: function (a = 1, k = 2) { return process.env[k]; } };\n" + far + "o.fetch(1, \"KEY_NAME\"); o.fetch(\"NOT_A_KEY\"); o.fetch(\"a,b\", \"KEY_TWO\"); o.fetch(`a,b`, \"KEY_THREE\"); o.fetch(f(a, b), \"KEY_FOUR\");", []string{"name KEY_FOUR", "name KEY_NAME", "name KEY_THREE", "name KEY_TWO", "dynamic k 1"}},
		{"function outer(k) { function inner(k) { return process.env[k]; }\n" + far + "return inner(\"INNER_NAME\"); } inner(\"NOT_A_KEY\"); outer(\"NOT_A_KEY\");", []string{"name INNER_NAME", "dynamic k 1"}},
		{"function wrap(k) { return f(k, process.env[k2]); } function pick({ a, b }, k) { return process.env[k]; }\n" + far + "wrap(\"NOT_A_KEY\"); pick(o, \"PICKED\", \"NOT_A_KEY\");", []string{"name PICKED", "dynamic k 2"}},
		{"function getEnv(k) { return process.env[k]; }\n" + far + "getEnv(`${k}`); getEnv(\"ENV_NAMED\"); getEnv(`ENV_TEMPLATE`); x.getEnvVar(`OTHER_FILE_TEMPLATE`); getEnv?.(`OPT_${a}_END`);", []string{"name ENV_NAMED", "name ENV_TEMPLATE", "name OTHER_FILE_TEMPLATE", "family OPT_*_END", "dynamic getEnv(`${k}`) 1", "dynamic k 1"}},
		{"var read = function impl(k) { return process.env[k]; };\n" + far + "read(\"NAMED_EXPR\"); impl(\"NOT_IN_SCOPE\");", []string{"name NAMED_EXPR", "dynamic k 1"}},
		{"function readSetting(name, fallback = \"\") { return process.env[name] ?? fallback; } const r = (k, o = {}) => process.env[k];\n" + far + "readSetting(\"WITH_DEFAULT\", \"off\"); r(\"ARROW_DEFAULT\");", []string{"name ARROW_DEFAULT", "name WITH_DEFAULT", "dynamic k 1", "dynamic name 1"}},
		{"function a(n) { return n in process.env } function b(n) { return Object.hasOwn(process.env, n) } function c(n) { return Reflect.get(process.env, n) } function d(n) { const v = process.env; return v[n] } function e(n) { return (process.env)?.[ n ] } function f(n) { return globalThis.process.env[n] } function g(n) { return Object.prototype.hasOwnProperty.call(process.env, n) } function h(n) { return process.env.hasOwnProperty(n) }\n" + far + "a(\"IN\"); b(\"HAS_OWN\"); c(\"REFLECT\"); d(\"ALIASED\"); e(\"OPTIONAL\"); f(\"GLOBAL\"); g(\"PROTO\"); h(\"METHOD\");", []string{"name ALIASED", "name GLOBAL", "name HAS_OWN", "name IN", "name METHOD", "name OPTIONAL", "name PROTO", "name REFLECT", "dynamic n 2"}},
		{"function get(k) { return process.env[k]; }\n" + far + "get(...xs); get?.(\"OPTIONAL_CALL\"); (0, get)(\"COMMA_CALL\"); get(" + strings.Repeat("a.b + ", 30) + "c); function of(k) { return process.env[k]; } for (const x of of(z)) {}", []string{"name COMMA_CALL", "name OPTIONAL_CALL", "dynamic get(...) 2", "dynamic k 2", "dynamic unsure place of 1", "dynamic z 1"}},
		{"import K from \"m\"; var K = \"IMPORTED\"; export const vars = process.env; function get(k) { return process.env[k]; } var v = process.env; var env2 = process.env;\n" + far + "get(K); vars.EXPORTED; f(v /* v */, 1); g(v // v\n, 2); h(v, \"v\"); { const { ...v } = o; } x = v.AFTER_REST; try {} catch (v) {} y = v.AFTER_CATCH; spawn(c, { env: env2 }); if (x === env2 || typeof env2) {}", []string{"name AFTER_CATCH", "name AFTER_REST", "name EXPORTED", "dynamic ( v , 3", "dynamic : env } 1", "dynamic K 1", "dynamic env: env 1", "dynamic k 1", "dynamic load \"m\" 1"}},
		{"var p1 = require(\"node:process\").env, p2 = foo.process.env, p3 = global[\"process\"].env, p4 = foo[\"process\"].env, p5 = need(\"process\").env, p6 = process[\"env\"], p7 = process[\"other\"], p8 = process.argv, e = process.env, a = e && x, c = y ? {} : e, o = e || {}, m = (0, e), f2 = e, f3 = f2, f4 = f3, n; n ??= process.env; o1.get = function (k) { return process.env[k]; }; class C { read = (k) => process.env[k] } q = { look(k) { return process.env[k]; } };\n" + far + "p1.NODE; p2.NOT_FOO; p3.GLOBAL_INDEX; p4.NOT_FOO_INDEX; p5.NOT_NEED; p6.INDEX_ENV; p7.NOT_OTHER; p8.NOT_ENV; a.NOT_AND; c.COND_ELSE; o.OR_VAR; m.COMMA_VAR; f4.CHAIN4; n.NULLISH_ASSIGN; o1.get(\"DOT_ASSIGN\"); r.read(\"CLASS_FIELD\"); q.look(\"OBJ_METHOD\");", []string{"name CHAIN4", "name CLASS_FIELD", "name COMMA_VAR", "name COND_ELSE", "name DOT_ASSIGN", "name GLOBAL_INDEX", "name INDEX_ENV", "name NODE", "name NULLISH_ASSIGN", "name OBJ_METHOD", "name OR_VAR", "dynamic \"process\" handed out 1", "dynamic ).env 2", "dynamic = e & 1", "dynamic = process[\"env\"] , 1", "dynamic ].env 2", "dynamic k 3", "dynamic p.INDEX_ENV 1", "dynamic p.NOT_ENV 1", "dynamic process handed out 1"}},
		{"class P { #read(k) { return process.env[k]; } static #s(k) { return process.env[k]; } #f = (k) => process.env[k]; #vars = process.env; #w; load() {\n" + far + "return [this.#read(\"PRIV_M\"), P.#s(\"PRIV_S\"), this.#f(\"PRIV_F\"), this.#vars.PRIV_V, this.#read(x.y), #read in o]; } set() { this.#w = process.env; this.#w.PRIV_W; } }", []string{"name PRIV_F", "name PRIV_M", "name PRIV_S", "name PRIV_V", "name PRIV_W", "dynamic k 3", "dynamic this.#vars 1", "dynamic x.y 1"}},
		{"import proc from \"node:process\"; import process$2 from 'process'; import * as ns from 'process'; import {env, env as ev, argv} from \"node:process\"; import other from \"processes\"; import {default as dp} from \"process\"; import {default as nd} from \"m\"; const dv = dp.env, nv = nd.env, vars = proc.env, n1 = ns.env, o1 = other.env; function readSetting(key) { return process$2.env[key]; }\n" + far + "vars.IMPORTED; process$2.env.ROLLUP; readSetting('ROLLUP_HELPER'); n1.NS; env.IMP_ENV; ev.IMP_ENV_AS; argv.NOT_ENV; o1.NOT_PROCESS; dv.DEFAULT_AS; nv.NOT_DEFAULT;", []string{"name DEFAULT_AS", "name IMPORTED", "name IMP_ENV", "name IMP_ENV_AS", "name NS", "name ROLLUP", "name ROLLUP_HELPER", "dynamic \"node:process\" handed out 1", "dynamic \"process\" handed out 1", "dynamic = ns.env , 1", "dynamic = proc.env , 1", "dynamic argv.NOT_ENV 1", "dynamic dp.env 1", "dynamic env.IMP_ENV 1", "dynamic import {env} from node:process 2", "dynamic key 1", "dynamic load \"m\" 1", "dynamic load \"processes\" 1", "dynamic nd.env 1", "dynamic other.env 1"}},
		{"const g = typeof globalThis !== \"undefined\" ? globalThis : global, vars = g.process.env, p = process, e = p.env, w = __webpack_require__.g.process.env, proc = typeof process !== \"undefined\" ? process : undefined, v2 = proc?.env ?? {}, sv = self.process.env, nv = x ?? process.env, q = p.argv;\n" + far + "vars.GLOBAL_ALIAS; e.PROC_ALIAS; w.WEBPACK; v2.TYPEOF_PROC; sv.SELF; nv.NULLISH; q.NOT_ENV;", []string{"name GLOBAL_ALIAS", "name NULLISH", "name PROC_ALIAS", "name SELF", "name TYPEOF_PROC", "name WEBPACK", "dynamic = p.env , 1", "dynamic global handed out 1", "dynamic globalThis handed out 1", "dynamic proc?.env 1", "dynamic process handed out 1", "dynamic q.NOT_ENV 1"}},
		{"var __name = (target, value) => __defProp(target, \"name\", { value }); var readSetting = /* @__PURE__ */ __name((name) => process.env[name], \"readSetting\"), get = __name2(function (k) { return process.env[k]; }, \"get\"); function has(n) { return Reflect.has(process.env, n) }\n" + far + "readSetting(\"KEEPNAMES\"); get(\"KEEPNAMES_FN\"); has(\"REFLECT_HAS\");", []string{"name KEEPNAMES", "name KEEPNAMES_FN", "name REFLECT_HAS", "dynamic k 1", "dynamic name 1"}},
		{"function get(k) { return process.env[k]; } var K = \"FOR_OF_BOUND\"; for (K of xs); class S { static { sb = process.env } } lbl: { l = process.env } new F(n2 = process.env); (tg = process.env).f`x`; switch (x) { case 1: sw = process.env }\n" + far + "get(K); sb.STATIC_BLOCK; l.LABELLED; n2.NEW_ARG; tg.TAG; sw.SWITCH_CASE;", []string{"name LABELLED", "name NEW_ARG", "name STATIC_BLOCK", "name SWITCH_CASE", "name TAG", "dynamic K 1", "dynamic k 1"}},
		{"const g2 = window, w2 = window.env, ge = globalThis.env, e0 = process.env; function hw(n) { return g2.env[n]; } function hp(n) { return process[n]; } function hr(n) { const pv = process; return pv.process.env[n]; } class V { #v = e0; static { y = new V().#v.PRIV_FIELD; } } { const v = process.env;\n" + far + "v.SCOPED_ENV; } { const v = process;\n" + far + "v.NOT_A_KEY; } hw(\"WIN_HELPER\"); hp(\"PROC_HELPER\"); hr(\"PROC_PROC\"); w2.WIN_ENV; ge.GLOBAL_ENV;", []string{"name PRIV_FIELD", "name SCOPED_ENV", "dynamic ge.GLOBAL_ENV 1", "dynamic globalThis.env 1", "dynamic n 2", "dynamic process[...] 1", "dynamic pv handed out 1", "dynamic v handed out 2", "dynamic v.SCOPED_ENV 1", "dynamic w.WIN_ENV 1", "dynamic window.env 1"}},
		{"var proc = __require(\"process\"), p2 = __webpack_require__(\"process\"), m = require$1(\"node:process\"), e1 = __toESM(require(\"node:process\")).default.env, e2 = __importDefault(__require(\"process\")).default, e3 = _interopRequireWildcard(other(\"process\")), cr = createRequire(\"process\"), v1 = proc.env, v2 = p2.env, v3 = m.env, v5 = e2.env, v6 = e3.env, v7 = cr.env; function rs(key) { return proc.env[key]; } async function f() { const p3 = await import(\"node:process\"), v8 = p3.env;\n" + far + "return v8.AWAIT_IMPORT; }\n" + far + "v1.SHIM; v2.WEBPACK_SHIM; v3.SHIM_DOLLAR; e1.TO_ESM; v5.IMPORT_DEFAULT; v6.NOT_OTHER; v7.NOT_CREATE; rs(\"SHIM_HELPER\");", []string{"name AWAIT_IMPORT", "name IMPORT_DEFAULT", "name SHIM", "name SHIM_DOLLAR", "name SHIM_HELPER", "name TO_ESM", "name WEBPACK_SHIM", "dynamic \"node:process\" handed out 2", "dynamic \"process\" handed out 3", "dynamic = proc.env , 1", "dynamic __require(\"process\") handed out 2", "dynamic cr.env 1", "dynamic default.env 1", "dynamic e.env 2", "dynamic key 1", "dynamic m.env 1", "dynamic p.env 2", "dynamic require(\"node:process\") handed out 2"}},
		{"class S { #env = process.env; #vars = process.env; #v; #w; #get(key) { return this.#env[key]; } load() { this.#v ||= process.env; this.#w ??= process.env;\n" + far + "const { A_DESTRUCT: a, B_DESTRUCT: b } = this.#vars; return [this.#get(\"PRIV_FIELD_HELPER\"), a, b, this.#v.OR_ASSIGN, this.#w.NULLISH_PRIV]; } }", []string{"name A_DESTRUCT", "name B_DESTRUCT", "name NULLISH_PRIV", "name OR_ASSIGN", "name PRIV_FIELD_HELPER", "dynamic key 2", "dynamic this.#env 1", "dynamic this.#vars 1"}},
		{"import proc from \"process\"; const {env} = process, {env: e} = proc, {process: gp} = globalThis, {argv: av} = process; let ee; ({env: ee} = require(\"process\")); const vars = env; var nv = __name(process.env, \"nv\");\n" + far + "vars.DESTRUCT_ENV; e.DESTRUCT_RENAME; gp.env.DESTRUCT_GLOBAL; ee.DESTRUCT_ASSIGN; av.NOT_ENV; nv.NAME_VALUE;", []string{"name DESTRUCT_ASSIGN", "name DESTRUCT_ENV", "name DESTRUCT_GLOBAL", "name DESTRUCT_RENAME", "name NAME_VALUE", "dynamic av.NOT_ENV 1", "dynamic env: ee 1", "dynamic globalThis handed out 1", "dynamic proc handed out 1", "dynamic process handed out 3", "dynamic require(\"process\") handed out 2", "dynamic vars.DESTRUCT_ENV 1", "dynamic {env} = proc 1", "dynamic {env} = process 1", "dynamic {env} = require 1"}},
		{"var pr = __require(\"process\"), w = __toESM(pr), we = w.env, ip = __toESM(require(\"process\")), vd = ip.default.env, st = __importStar(require(\"node:process\")).env;\n" + far + "we.WRAP_VAR; vd.DEFAULT_VAR; st.IMPORT_STAR;", []string{"name DEFAULT_VAR", "name IMPORT_STAR", "name WRAP_VAR", "dynamic ).env 1", "dynamic ip.default.env 1", "dynamic pr handed out 1", "dynamic require(\"node:process\") handed out 2", "dynamic require(\"process\") handed out 2", "dynamic w.env 1"}},
		{"import {env as iv} from \"node:process\";\n" + far + "iv.IMPORT_ALONE;", []string{"name IMPORT_ALONE", "dynamic \"node:process\" handed out 1", "dynamic import {env} from node:process 1"}},
		{"class X { #vars = process.env; m() { return #vars in o; } static {\n" + far + "f(new X().#vars); } }", []string{"dynamic . #vars ) 1", "dynamic new X().#vars 1", "dynamic return #vars in 1"}},
		{"var n1 = __nccwpck_require__(\"process\"), n2 = require$2(\"node:process\"), n3 = _interopRequireDefault(require(\"process\")).default, n4 = _interopRequireWildcard(require(\"process\")), n5 = __toESM(require(\"process\"), (ra = process.env)); const {env: dv2 = {}} = process, {[\"env\"]: cv} = process, {process: {env: nv2}} = globalThis; function r1(k) { return n1.env[k]; } function r2(k) { return n2.env[k]; } function r3(k) { return n3.env[k]; } function r4(k) { return n4.env[k]; } class P { #vars = process.env; m() {\n" + far + "const {OPT_A: a} = this?.#vars, {PAREN_B: b} = (this).#vars; return [a, b, g(c, this).#vars]; } } async function g() { const {default: dp2} = await import(\"node:process\"), dv3 = dp2.env;\n" + far + "return dv3.AWAIT_DEFAULT; }\n" + far + "r1(\"NCC\"); r2(\"DOLLAR\"); r3(\"BABEL_DEFAULT\"); r4(\"BABEL_WILDCARD\"); ra.REST_ARG; dv2.DEFAULTED; cv.COMPUTED; nv2.NESTED;", []string{"name AWAIT_DEFAULT", "name BABEL_DEFAULT", "name BABEL_WILDCARD", "name COMPUTED", "name DEFAULTED", "name DOLLAR", "name NCC", "name NESTED", "name OPT_A", "name PAREN_B", "name REST_ARG", "dynamic \"node:process\" handed out 2", "dynamic \"process\" handed out 1", "dynamic . #vars ] 1", "dynamic dp.env 1", "dynamic g().#vars 1", "dynamic globalThis handed out 1", "dynamic k 4", "dynamic process handed out 3", "dynamic require(\"process\") handed out 5", "dynamic this.#vars 1", "dynamic this?.#vars 1", "dynamic {...} = #vars ; 1", "dynamic {env} = globalThis 1", "dynamic {env} = process 3", "dynamic {env} pattern 1"}},
		{"async function f() { const mod = await import(\"node:process\"), p = mod.default, cfg = p.env, {default: q} = mod, qc = q.env;\n" + far + "return [cfg.ESM_DEFAULT, qc.DESTRUCTURED_DEFAULT]; } var a=__toESM(require(\"process\")),b=a.default,c=b.env; function g(k){return b.env[k]}\n" + far + "c.MINIFIED_DEFAULT; g(\"HELPER_DEFAULT\"); const procName = \"process\", pv = globalThis[procName].env; let v, w, dv, [av, extra] = [process.env]; ({env: dv = {}} = process); ({process: {env: v}} = globalThis); ({[\"env\"]: w} = process); let env, rest; ({env} = process); const e2 = env; ({...rest} = process); const [s1, s2] = [...pre, process.env], d = process.env.default; { const window = process.env, w2 = window;\n" + far + "w2.LOCAL_WINDOW; }\n" + far + "pv.CONST_INDEX; v.NESTED_ASSIGN; w.COMPUTED_ASSIGN; av.ARRAY_PATTERN; dv.DEFAULT_ASSIGN; e2.SHORTHAND_ASSIGN; rest.NOT_ENV; s2.NOT_ENV; d.NOT_ENV;", []string{"name ARRAY_PATTERN", "name COMPUTED_ASSIGN", "name CONST_INDEX", "name DEFAULT_ASSIGN", "name DESTRUCTURED_DEFAULT", "name ESM_DEFAULT", "name HELPER_DEFAULT", "name LOCAL_WINDOW", "name MINIFIED_DEFAULT", "name NESTED_ASSIGN", "name SHORTHAND_ASSIGN", "name default", "dynamic \"node:process\" handed out 1", "dynamic \"process\" handed out 1", "dynamic ].env 1", "dynamic b.env 1", "dynamic d.NOT_ENV 1", "dynamic env: env 1", "dynamic env: v 1", "dynamic env: w 1", "dynamic env: {} 1", "dynamic globalThis handed out 1", "dynamic globalThis[...] 1", "dynamic k 1", "dynamic p.env 1", "dynamic process handed out 5", "dynamic q.env 1", "dynamic require(\"process\") handed out 2", "dynamic rest.NOT_ENV 1", "dynamic s.NOT_ENV 1", "dynamic {env} = globalThis 1", "dynamic {env} = process 4"}},
		{"with (o) { wv = process.env }\n" + far + "wv.WITH_BODY;", []string{"name WITH_BODY"}},
		{"var e = process.env; const c1 = {...e}, c2 = {a: 1, ...process.env}, c3 = ({...e}), c4 = x ?? {...e}, c5 = y || {...process.env}, c6 = Object.assign({}, e), t = {}, nc = {...other}, nf = Object.freeze(other); Object.assign(t, x, e); const c7 = Object.freeze(e), c8 = Object.seal(process.env), c9 = structuredClone(e);\n" + far + "c1.SPREAD; c2.SPREAD_EXTRA; c3.SPREAD_PAREN; c4.SPREAD_NULLISH; c5.SPREAD_OR; c6.ASSIGN_RESULT; t.ASSIGN_TARGET; c7.FREEZE; c8.SEAL; c9.CLONE; nc.NOT_ENV; nf.NOT_FROZEN;", []string{"name ASSIGN_RESULT", "name ASSIGN_TARGET", "name CLONE", "name FREEZE", "name SEAL", "name SPREAD", "name SPREAD_EXTRA", "name SPREAD_NULLISH", "name SPREAD_OR", "name SPREAD_PAREN", "dynamic nc.NOT_ENV 1"}},
		{"function getEnvironment() { return process.env; } const arrow = () => process.env, wrap = () => ({...process.env}); class K { m() { return process.env; } run() {\n" + far + "return this.m().CLASS_METHOD; } } const ob = { vars() { return process.env; } }; function notEnv() { return {}; } function args(a, b) { return process.env; }\n" + far + "getEnvironment().GETTER_FN; const v = getEnvironment(); v.GETTER_VAR; arrow().ARROW_BODY; wrap().ARROW_COPY; ob.vars().OBJ_METHOD; notEnv().NOT_ENV; args(1, 2).WITH_ARGS; getEnvironment()[k];", []string{"name ARROW_BODY", "name ARROW_COPY", "name CLASS_METHOD", "name GETTER_FN", "name GETTER_VAR", "name OBJ_METHOD", "name WITH_ARGS", "dynamic k 1", "dynamic notEnv().NOT_ENV 1"}},
		{"const opts = {vars: process.env, other: 1}; const {vars} = opts; class H { vf = process.env; static sv = process.env; constructor() { this.tv = process.env; } go() {\n" + far + "return [this.tv.THIS_PROP, this.vf.CLASS_FIELD]; } } const fz = Object.freeze({env: process.env});\n" + far + "opts.vars.OBJ_PROP; vars.OBJ_DESTRUCT; opts.other.NOT_ENV; H.sv.STATIC_FIELD; fz.env.FROZEN_HOLDER; spawn(c, opts.vars);", []string{"name CLASS_FIELD", "name FROZEN_HOLDER", "name OBJ_DESTRUCT", "name OBJ_PROP", "name STATIC_FIELD", "name THIS_PROP", "dynamic , vars ) 1", "dynamic options opts.vars 1", "dynamic opts.other.NOT_ENV 1", "dynamic opts.vars 1", "dynamic {vars} pattern 1"}},
		{"let q, r, s, u, o = {}; [q] = [process.env]; for ([r] of [[process.env]]) {} for (const [s2] of [[process.env]]) { s = s2; } for ({env: u} of [process]) {} const [[nn]] = [[process.env]], [a1, a2] = [1, process.env], [b1, b2] = [...xs, process.env]; ({env: o.e} = process); function pd({env: pe} = process) {\n" + far + "return pe.PARAM_DEFAULT; }\n" + far + "q.ARRAY_ASSIGN; r.FOR_OF_ASSIGN; s.FOR_OF_DECL; u.FOR_OF_OBJECT; nn.NESTED_ARRAY; a2.SECOND; a1.NOT_ENV; b2.NOT_ENV; o.e.MEMBER_TARGET;", []string{"name ARRAY_ASSIGN", "name FOR_OF_ASSIGN", "name FOR_OF_DECL", "name FOR_OF_OBJECT", "name MEMBER_TARGET", "name NESTED_ARRAY", "name PARAM_DEFAULT", "name SECOND", "dynamic a.NOT_ENV 1", "dynamic b.NOT_ENV 1", "dynamic env: o.e 1", "dynamic env: u 1", "dynamic process handed out 3", "dynamic {env} = process 2", "dynamic {env} parameter 1"}},
		{"var e = process.env; const t2 = {}; const c10 = Object.assign(t2, e);\n" + far + "t2.ASSIGN_BOTH; c10.ASSIGN_RESULT_TOO;", []string{"name ASSIGN_BOTH", "name ASSIGN_RESULT_TOO"}},
		{"function getEnvironment() { return process.env; } const ob = { vars() { return process.env; } }; function args(a, b) { return process.env; } class P { #g() { return process.env; } m2() { const pv = this.#g();\n" + far + "return pv.PRIV_GETTER; } } function outerGet() { function inner() { return 1; } return process.env; }\n" + far + "const mv = ob.vars(); mv.METHOD_VAR; outerGet().NESTED_RETURN; getEnvironment?.().OPT_CALL; args(\"a)b\", 2).STR_ARG; args(f(1), 2).NESTED_ARG; args(/x/).REGEX_ARG;", []string{"name METHOD_VAR", "name NESTED_ARG", "name NESTED_RETURN", "name OPT_CALL", "name PRIV_GETTER", "name STR_ARG", "dynamic unsure place args() 1"}},
		{"const opts = {vars: process.env}; class H { constructor() { this.tv = process.env; } } const o3 = {inner: process.env};\n" + far + "const ov = opts.vars; ov.VIA_VAR; const h2 = new H(); h2.tv.INSTANCE_PROP; opts.vars[\"IDX_PROP\"]; opts.vars[k3]; const {wrap: {inner: z3}} = o3; z3.NOT_ENV; const {vars: {default: dd}} = opts; dd.NOT_DEFAULT; opts.cnt += process.env; opts.cnt.NOT_ADDED; globalThis.gcfg = process.env; globalThis.gcfg.GLOBAL_PROP;", []string{"name GLOBAL_PROP", "name IDX_PROP", "name INSTANCE_PROP", "name VIA_VAR", "dynamic k 1", "dynamic opts.vars 1", "dynamic z.NOT_ENV 1", "dynamic {vars} pattern 1"}},
		{"let w, q2, r2; for (w of [...process.env]) {} [q2, ...r2] = [1, process.env];\n" + far + "w.NOT_ITER; r2.NOT_REST;", nil},
		{"const only = {vars: process.env};\n" + far + "only.vars.ONLY_PROP;", []string{"name ONLY_PROP", "dynamic only.vars 1"}},
		{"const e2 = process.env, o4 = {held: e2}, ee = process.env, KK = \"NOT_KEY\"; let q3, r3; [q3, r3] = [...xs, process.env]; function hs(k) { return ee.sub[k]; }\n" + far + "o4.held.ALIAS_HELD; ee.sub[KK]; r3.NOT_SHIFTED; hs(\"NOT_HELPER\");", []string{"name ALIAS_HELD", "name sub", "dynamic : e } 1"}},
		{"class K { constructor(o) { this.baseEnv = o.baseEnv ?? process.env; this.environment = o.environment || process.env; this.childVars = {...process.env, X: 1}; this.picked = o.f ? o.v : process.env; } vars = x || process.env; static svars = {...process.env}; m() {\n" + far + "return [this.baseEnv.NULLISH_THIS, this.environment.OR_THIS, this.childVars.SPREAD_THIS, this.picked.COND_THIS, this.vars.OR_FIELD]; } } const cfg = {environment: {...process.env}, frozen: Object.freeze({...process.env}), held: Object.freeze(process.env), seq: (0, process.env)}, c2 = {}; c2.environment = {...process.env}; c2.a ||= process.env; c2.b ??= process.env; const c3 = {vars: {}}; Object.assign(c3.vars, process.env);\n" + far + "K.svars.SPREAD_STATIC; cfg.environment.SPREAD_LITERAL; cfg.frozen.FROZEN_SPREAD; cfg.held.FROZEN_LITERAL; cfg.seq.COMMA_LITERAL; c2.environment.SPREAD_MEMBER; c2.a.OR_EQ_PROP; c2.b.NULLISH_EQ_PROP; c3.vars.ASSIGN_MEMBER;", []string{"name ASSIGN_MEMBER", "name COMMA_LITERAL", "name COND_THIS", "name FROZEN_LITERAL", "name FROZEN_SPREAD", "name NULLISH_EQ_PROP", "name NULLISH_THIS", "name OR_EQ_PROP", "name OR_FIELD", "name OR_THIS", "name SPREAD_LITERAL", "name SPREAD_MEMBER", "name SPREAD_STATIC", "name SPREAD_THIS", "dynamic ( vars , 1", "dynamic K.svars 1", "dynamic baseEnv 1", "dynamic c.environment 1", "dynamic c.vars 1", "dynamic cfg.environment 1", "dynamic environment 1", "dynamic o.baseEnv 1", "dynamic o.environment 1", "dynamic this.baseEnv 1", "dynamic this.childVars 1", "dynamic this.environment 1", "dynamic this.vars 1", "dynamic vars: {} 1"}},
		{"const {NODE_OPTIONS, ...childVars} = process.env, e = process.env, {A: a1, ...aliasRest} = e; let assigned; ({B: b1, ...assigned} = process.env); function pd({C, ...paramRest} = process.env) {\n" + far + "return paramRest.REST_PARAM; } const cfg = {get vars() { return process.env; }, n: 1}; class G { get vars() { return {...process.env}; } m() {\n" + far + "return this.vars.CLASS_GETTER; } }\n" + far + "childVars.REST_DECL; aliasRest.REST_ALIAS; assigned.REST_ASSIGN; cfg.vars.OBJECT_GETTER;", []string{"name A", "name B", "name C", "name CLASS_GETTER", "name NODE_OPTIONS", "name OBJECT_GETTER", "name REST_ALIAS", "name REST_ASSIGN", "name REST_DECL", "name REST_PARAM", "dynamic cfg.vars 1", "dynamic this.vars 1", "dynamic {...} = e 1", "dynamic {...} = e ; 1"}},
		{"const j = JSON.parse(JSON.stringify(process.env)), fe = Object.fromEntries(Object.entries(process.env).filter(([k]) => k)), nj = JSON.parse(JSON.stringify(other)), nf = Object.fromEntries(Object.entries(other)); class T { vars = process.env; m() { const {vars} = this;\n" + far + "return vars.THIS_DESTRUCT; } } const lit = {vars: process.env, get() { return this.vars; }}; globalThis.gx = process.env; function g() { return process.env; } const o = {vars: process.env}, m = {getVars() { return process.env; }};\n" + far + "j.JSON_COPY; fe.FROM_ENTRIES; nj.NOT_JSON; nf.NOT_ENTRIES; lit.get().LITERAL_THIS; window.gx.WINDOW_HOLDER; (g()).PAREN_CALL; ((o.vars)).PAREN_PROP; (o).vars.PAREN_HOLDER; (0, m.getVars)().COMMA_CALLEE; f(g()).NOT_CALL; ((o.vars).NESTED_GROUP).x; const cv = (0, m.getVars)(); cv.COMMA_VAR;", []string{"name COMMA_CALLEE", "name COMMA_VAR", "name FROM_ENTRIES", "name JSON_COPY", "name LITERAL_THIS", "name NESTED_GROUP", "name PAREN_CALL", "name PAREN_HOLDER", "name PAREN_PROP", "name THIS_DESTRUCT", "name WINDOW_HOLDER", "dynamic ( g() ) 1", "dynamic o.vars 1", "dynamic return vars ; 1", "dynamic this.vars 1", "dynamic {vars} pattern 1"}},
		{"function late() { const v = o8.vars; return v.LATE_PROP; } function early(k) { return o9.vars[k]; } const o8 = {}, o9 = {vars: process.env}; o8.vars = process.env; const sv = {}, o5 = {vars: sv}, o6 = {p: process}, o7 = {}, m = {get(k) { return process.env; }}; o7.vars = process.env; function g() { return process.env; }\n" + far + "early(\"HELPER_EARLY\"); o5.vars.NOT_HELD; o6.p.NOT_PROC; o10.vars.otherholder; m.get(k).length; m.get(k).NAMED_GET; g([1, 2]).BRACKET_ARG; g({a: 1}).BRACE_ARG; g(x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x+x).FAR_ARG;", []string{"name BRACE_ARG", "name BRACKET_ARG", "name HELPER_EARLY", "name LATE_PROP", "name NAMED_GET", "dynamic get() 1", "dynamic k 1", "dynamic o.vars 1", "dynamic process handed out 1", "dynamic unsure place g() 1", "dynamic vars: sv 1"}},
		{"const cfg = {env: process.env}, c4 = {}; let u, w; c4.l = {...process.env} || y; c4.r = ok && {...process.env}; c4.s = (u = {...process.env}); c4.t = (w ||= {...process.env}); c4.v = Object.assign({}, {...process.env});\n" + far + "cfg.env.STEP_PROP; cfg.env[k]; c4.l.OR_LEFT; c4.r.AND_RIGHT; c4.s.ASSIGN_CHAIN; c4.t.OR_ASSIGN_CHAIN; c4.v.ASSIGN_COPY;", []string{"name AND_RIGHT", "name ASSIGN_CHAIN", "name ASSIGN_COPY", "name OR_ASSIGN_CHAIN", "name OR_LEFT", "name STEP_PROP", "dynamic k 1"}},
		{"class Q { get #pv() { return process.env; } m() {\n" + far + "return this.#pv.PRIV_GETTER; } } const lit = {litvars: process.env, get() { return this.litvars; }}, lo = {m() { class In { constructor() { this.cv = process.env; } } this.after = process.env; }}, la = {m() {}}; f({n() { this.lx = process.env; }});\n" + far + "lit.get().LIT_SELF; h3.cv.INNER_CLASS; lo.after.restoredname; la.lx.notla; lo.cv.notlo;", []string{"name INNER_CLASS", "name LIT_SELF", "name PRIV_GETTER", "name restoredname", "dynamic cv 1", "dynamic lx 1", "dynamic return litvars ; 1", "dynamic this.litvars 1"}},
		{"const base = {init() { this.vars = process.env; ({env: this.tv} = process); Object.assign(this.av, process.env); }}, obj = Object.create(base); obj.init(); const mixin = {setup() { this.mv = process.env; }}; class K { constructor() { mixin.setup.call(this); } m() {\n" + far + "return [this.mv.MIXIN_THIS, this.tv.TARGET_THIS, this.av.ASSIGN_THIS]; } }\n" + far + "obj.vars.CREATE_THIS;", []string{"name ASSIGN_THIS", "name CREATE_THIS", "name MIXIN_THIS", "name TARGET_THIS", "dynamic ( av , 1", "dynamic env: this.tv 1", "dynamic obj.vars 1", "dynamic process handed out 1", "dynamic {env} = process 1"}},
		{"const {PORT = 3000, MERGED, ...restM} = {...defaults, ...process.env}, {FROZEN_KEY} = Object.freeze(process.env), {CLONE_KEY} = structuredClone(process.env), {ASSIGN_KEY} = Object.assign({}, process.env), {ENTRY_KEY} = Object.fromEntries(Object.entries(process.env)), {NOT_COPY} = {...defaults}, {[kc]: kv} = {...process.env}; let ak, restA; ({ASSIGNED_KEY: ak, ...restA} = {...process.env});\n" + far + "restM.REST_MERGED; restA.REST_ASSIGNED;", []string{"name ASSIGNED_KEY", "name ASSIGN_KEY", "name CLONE_KEY", "name ENTRY_KEY", "name FROZEN_KEY", "name MERGED", "name PORT", "name REST_ASSIGNED", "name REST_MERGED", "dynamic {...} = copy 1"}},
		{"var self = {}; self.sv = process.env; function umd(global, window) { global.gv = process.env; window.wv = process.env; } globalThis.realg = process.env; const [fz] = [Object.freeze(process.env)], sv2 = {}, o5 = {vars: sv2}; function hv(k) { return o5.vars[k]; } class TA { constructor() { const that = this; that.thatv = process.env; Object.assign(this, {asv: process.env}); } m() {\n" + far + "return [this.thatv.THAT_ALIAS, this.asv.ASSIGN_THIS_LITERAL]; } } const o = {}, arr = []; let v1; o.a = o.b = v1 = process.env; exports.x = exports.y = void 0; o.ix = arr[0] = {...process.env}; o.iy = arr[1] ||= {...process.env}; o.r = g().q = process.env; function hv2(k) { return o7.vars[k]; } const sv3 = {}, o7 = {vars: sv3}; const ta = Object.assign(this, {tv2: process.env});\n" + far + "window.sv.NOT_LOCAL_SELF; globalThis.gv.NOT_UMD_GLOBAL; window.realg.REAL_GLOBAL; fz.ARRAY_FROZEN; hv(\"NOT_HELPER_PROP\"); o.a.CHAIN_OUTER; o.b.CHAIN_INNER; v1.CHAIN_VAR; exports.x.NOT_EXPORT; o.ix.INDEX_CHAIN; o.iy.INDEX_OR_CHAIN; o.r.CALL_HOLDER_CHAIN; hv2(\"NOT_LATE_HELPER\"); ta.tv2.tolower;", []string{"name ARRAY_FROZEN", "name ASSIGN_THIS_LITERAL", "name CALL_HOLDER_CHAIN", "name CHAIN_INNER", "name CHAIN_OUTER", "name CHAIN_VAR", "name INDEX_CHAIN", "name INDEX_OR_CHAIN", "name REAL_GLOBAL", "name THAT_ALIAS", "name tolower", "dynamic global handed out 1", "dynamic o.vars 1", "dynamic vars: sv 2"}},
		{"class M {#a; #b; #c; #d; #e; #f; #g; g1() { return this.#a ??= {...process.env}; } g2() { return this.#b ||= process.env; } get g3() { return this.#c ??= process.env; } i4() { this.v4 = this.#d ??= process.env; } g5() { return (this.#e = {...process.env}); } g6() { return this._env ??= {...process.env}; } constructor() { this.v7 = this.#f = process.env; let that; that = this; that.v8 = process.env; let t3 = {}; t3 ||= this; t3.nv = process.env; } g9() { return this.#g = process.env; }\nm() { " + far + "return [this.g1().MEMO_NULLISH, this.g2().MEMO_OR, this.g3.MEMO_GETTER, this.v4.MEMO_PROP, this.g5().MEMO_ASSIGN, this.g6().MEMO_PUBLIC, this.v7.CHAIN_PRIVATE, this.v8.THAT_ASSIGNED, this.g9().RETURN_CHAIN, this.nv.NOT_THAT_OR]; } }\nconst od = {a: {}}; od.vars = od.a.b = process.env; var ze, zo = {}, zp = {}; zo.vars = ze = {}; Object.assign(ze, process.env); zp.vars = zp.cache = {}; Object.assign(zp.cache, process.env);\nclass Z {i() { let e; this.vars = e = {}; e = process.env; } j() { this.w = this.cache = {}; } load() { this.cache = process.env; }\nm() { " + far + "return [this.vars.Z5_THIS, this.w.Z6B_THIS]; } }\nconst {OR_KEY: k1} = o.e2 || process.env, {NULLISH_KEY} = o.e3 ?? process.env, {COND_KEY} = x ? o.e4 : process.env, {COPY_OR} = o.e5 || {...process.env}, {a: {NESTED_COPY}} = {a: {...process.env}}, {a: {NOT_NESTED}} = {a: {}, b: {...process.env}}, {c: {LAST_NESTED}} = {c: {}, c: {...process.env}}, {AND_KEY} = o.e6 && process.env, {CHAIN_KEY} = o.e7 = process.env;\nlet k2; ({ASSIGN_OR: k2} = this.vars || process.env); for (const {FOR_OF_COPY} of [{...process.env}]) {} async function af() { const {AWAIT_COPY} = await Object.freeze(process.env); }\n" + far + "od.vars.DEEP_CHAIN; zo.vars.Z5_VAR; zp.vars.Z6B_DOT;", []string{"name AND_KEY", "name ASSIGN_OR", "name AWAIT_COPY", "name CHAIN_KEY", "name CHAIN_PRIVATE", "name COND_KEY", "name COPY_OR", "name DEEP_CHAIN", "name FOR_OF_COPY", "name LAST_NESTED", "name MEMO_ASSIGN", "name MEMO_GETTER", "name MEMO_NULLISH", "name MEMO_OR", "name MEMO_PROP", "name MEMO_PUBLIC", "name NESTED_COPY", "name NULLISH_KEY", "name OR_KEY", "name RETURN_CHAIN", "name THAT_ASSIGNED", "name Z5_THIS", "name Z5_VAR", "name Z6B_DOT", "name Z6B_THIS", "dynamic ( cache , 1", "dynamic od.vars 1", "dynamic this._env 1", "dynamic this.vars 1", "dynamic vars: {} 3", "dynamic zo.vars 1", "dynamic zp.vars 1", "dynamic {...} = vars | 1"}},
		{"x = process.env.BEFORE_ERROR; (", []string{"name BEFORE_ERROR", "dynamic unsure parse-error 1 c3fc96ecca78 1"}},
	} {
		var got []string
		for _, entry := range ParseBundleEnv(tc.src) {
			if entry.Kind != "dynamic" {
				got = append(got, entry.Kind+" "+entry.Key)
			} else if !strings.Contains(entry.Key, "process.env") {
				got = append(got, fmt.Sprint(entry.Kind, " ", entry.Key, " ", entry.Count))
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("ParseBundleEnv(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

// A file past the parser, as a chain of over 1000 calls, is unsure by a hash
// of its text, so any change to it is a new entry. A use is placed only while
// its anchors come in order.
func TestParseBundleEnvUnsureFiles(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"OLD", "NEW"} {
		src := "v = process.env; v." + key + "; yargs()" + strings.Repeat(".option(\"o\")", 1001) + ";"
		sum := sha256.Sum256([]byte(src))
		if want := "unsure parse-error 1 " + hex.EncodeToString(sum[:6]); !slices.ContainsFunc(ParseBundleEnv(src), func(e EnvInventoryEntry) bool { return e.Key == want }) {
			t.Errorf("ParseBundleEnv(%s chain) has no %q", key, want)
		}
	}
	a, ok := envASTFile("v = process.env; v.X; v[k];", 0, "x.js")
	if a.bad = true; !ok || len(a.refs) == 0 {
		t.Fatalf("envASTFile = %v, %v", a, ok)
	}
	if a.settle(0); slices.ContainsFunc(a.refs, func(ref envRef) bool { return ref.at >= 0 }) {
		t.Errorf("refs out of order = %+v, want no place", a.refs)
	}
}

// envCallee names a call by its callee, with a bundler's marks off.
func TestEnvCallee(t *testing.T) {
	t.Parallel()

	for src, want := range map[string]string{"require$1(m)": "require", "__require2(m)": "require", "__nccwpck_require__(m)": "require", "__nccwpck_require__2(m)": "require", "__webpack_require__(m)": "require", "import(m)": "require", "__toESM(m)": "toESM", "_interopRequireWildcard(m)": "interopRequireWildcard", "createRequire(m)": "createRequire", "o.require(m)": ""} {
		ast, err := js.Parse(parse.NewInputString(src), js.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := envCallee(ast.List[0].(*js.ExprStmt).Value.(*js.CallExpr)); got != want {
			t.Errorf("envCallee(%s) = %q, want %q", src, got, want)
		}
	}
}

// A context is the code on both sides of a use. The ends of the source read
// as runs of ";", as a file separator does. Its tokens drop spaces, comments
// and what a minifier renames, and keep strings and short keywords.
func TestEnvContexts(t *testing.T) {
	t.Parallel()

	context := func(src string) string {
		entries := ParseBundleEnv(src)
		i := slices.IndexFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "dynamic" })
		return fmt.Sprint(entries[i].Count, entries[i].Context)
	}
	ends, use := strings.Repeat(";", 16), "leak(process.env[k], 1);"
	for pair, same := range map[[2]string]bool{
		{use, ends + use}: true, {use, use + ends}: true, {use, "/* x */ leak(process.env[k], 1) // x\n;"}: true,
		{use, "leak2(process.env[ab], 9);"}: true, {use, "keep(process.env[k], 1);"}: false, {use, "leak(process.env[k], x);"}: false,
		{"f(process.env[k], 'a');", "f(process.env[k], 'b');"}: false, {"if (process.env[k]);", "do (process.env[k]);"}: false,
		{"function of(zz) { return process.env[zz]; } for (const x of of(zy)) {}", "y(1);" + envFileSeparator + "function of(zz) { return process.env[zz]; } for (const x of of(zy)) {}"}: true,
	} {
		if got := context(pair[0]) == context(pair[1]); got != same {
			t.Errorf("context of %q equals that of %q: %v, want %v", pair[0], pair[1], got, same)
		}
	}
}

// TestReadBundleEnvFixture reads a small bundle shaped like Gemini's, with
// the forms that the real bundle reads LOG_STREAM, LOG_TOKENS and
// __MINIMATCH_TESTING_PLATFORM__ through.
func TestReadBundleEnvFixture(t *testing.T) {
	t.Parallel()

	dir := filepath.Join("..", "..", "tests", "fixtures", "env", "bundle")
	entries, err := ReadBundleEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Kind+" "+entry.Key)
	}
	want := []string{
		"name GEMINI_SANDBOX", "name GEMINI_WORKER_DEBUG", "name HTTPS_PROXY", "name LOG_STREAM",
		"name LOG_TOKENS", "name LRU_CACHE_IGNORE_AC_WARNING", "name NO_PROXY", "name SEATBELT_PROFILE",
		"name __MINIMATCH_TESTING_PLATFORM__", "name https_proxy",
		"family OTEL_EXPORTER_OTLP_*_HEADERS",
		"dynamic ... process.env ,", "dynamic = process.env ;", "dynamic Object.keys(process.env)", "dynamic process handed out",
		"dynamic {env} = process",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ReadBundleEnv() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The bundle is 3 JavaScript files of under 2 KiB.
	if _, err := readBundleEnv(dir, 2048, 2); err == nil || !strings.Contains(err.Error(), "more than 2") {
		t.Fatalf("readBundleEnv() past the file limit = %v, want an error", err)
	}
	if _, err := readBundleEnv(dir, 512, 3); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatalf("readBundleEnv() past the byte limit = %v, want an error", err)
	}
}

// TestParseBundleEnvWorkGrowsLinearly counts the bytes the parser reads, so
// that a key resolved through an assignment does not rescan the bundle. The
// count is the shared shellScanned, so the test does not run in parallel.
func TestParseBundleEnvWorkGrowsLinearly(t *testing.T) {
	work := func(n int) int {
		var src strings.Builder
		for i := range n {
			fmt.Fprintf(&src, "const KEY_%d = \"NAME_%d\"; process.env[KEY_%d]; var pad%d = 1;\n", i, i, i, i)
		}
		entries, read, _ := parseBundleEnv(src.String(), nil)
		for _, want := range []string{"NAME_0", fmt.Sprintf("NAME_%d", n-1)} {
			if !slices.Contains(entries, EnvInventoryEntry{Kind: "name", Key: want, Class: envClassUnclassified}) {
				t.Fatalf("parseBundleEnv() with %d keys misses %s", n, want)
			}
		}
		return read
	}
	small, large := work(200), work(2000)
	if large > 12*small {
		t.Fatalf("parseBundleEnv() read %d bytes for 200 keys and %d for 2000, want linear growth", small, large)
	}
}

// TestReadBundleEnvRefusesSymlinks fails on any symlink in the bundle, and
// keeps each file's text from reaching into the next.
func TestReadBundleEnvRefusesSymlinks(t *testing.T) {
	t.Parallel()

	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), `x = "SPLIT_NAME"`)
	mustWriteText(t, filepath.Join(bundle, "b.js"), `y in process.env;`)
	if entries, err := ReadBundleEnv(bundle); err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Key == "SPLIT_NAME" }) {
		t.Fatalf("ReadBundleEnv() = %v, %v; want no name across files", entries, err)
	}
	for _, link := range []string{"link.js", "link.txt", "dir"} {
		if err := os.Symlink(bundle, filepath.Join(bundle, link)); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("ReadBundleEnv() with %s = %v, want a symlink error", link, err)
		}
		os.Remove(filepath.Join(bundle, link))
	}
}

// TestReadBundleEnvRefusesLoadableFiles reads a .js file in any case, reads
// past the data files of the Gemini bundles, and fails on any other file and
// on a data file that starts as one that Node or the loader can run.
func TestReadBundleEnvRefusesLoadableFiles(t *testing.T) {
	t.Parallel()

	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "b.JS"), "process.env.UPPER_JS;")
	for _, name := range []string{"a.json", "b.md", "c.mdx", "d.mmd", "e.toml", "f.png", "g.sb", "THIRD_PARTY_NOTICES"} {
		mustWriteText(t, filepath.Join(bundle, name), "data")
	}
	if entries, err := ReadBundleEnv(bundle); err != nil || len(entries) != 1 || entries[0].Key != "UPPER_JS" {
		t.Fatalf("ReadBundleEnv() with data files = %v, %v, want UPPER_JS", entries, err)
	}
	for name, text := range map[string]string{"addon.node": "x", "x.ts": "x", "x.JSON": "{}", "helper": "x", "d.txt": "x", "a.json": "\x7fELF", "run.md": "#!/bin/sh", "a.png": "MZ", "blob.toml": "\x00asm"} {
		sub := filepath.Join(t.TempDir(), "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(sub, name), text)
		if _, err := ReadBundleEnv(filepath.Dir(sub)); err == nil || !strings.Contains(err.Error(), "unscanned") {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", name, err)
		}
	}
}

// A load of a data file other than JSON runs it as JavaScript unscanned, so
// the read refuses it, whether the path is a string, a template or a variable.
func TestReadBundleEnvRefusesDataLoads(t *testing.T) {
	t.Parallel()

	for _, src := range []string{
		`require("./notes.md");`, `__require('./x.TOML');`, "import(`./${dir}/run.mdx`);",
		`fork(path.join(__dirname, "p.toml"));`, `new Worker("./w.png", {});`, `require ( "THIRD_PARTY_NOTICES" )`,
		`cp.spawnSync(process.execPath, [join(d, "x.sb")]);`, `execFile("node", ["a.mmd"]);`, `process.dlopen(m, "a.md");`,
		`let p; p = "./run.md"; require(p);`, `const s = dir + '/x.toml'; createRequire(u)(s)`, `fork($s); var $s = "y.md"`, "fork(`${d}/w.sb${s}`);", `fork("a\")", "b.md");`,
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "loads a data file") {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", src, err)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), strings.Join([]string{
		`process.env.A;`, `require("./data.json"); require("fs"); import("./chunk.js");`,
		`const c = "./x.json"; require(c); fs.readFileSync("README.md"); p.require; x.import("a.md");`,
		`requireX("a.md"); xequire("a.md"); const n = "notes.md"; require(m); spawn("git", ["log"]); class C { #fork() {} m() { this.#fork("a.md"); } }`,
	}, "\n"))
	if entries, err := ReadBundleEnv(bundle); err != nil || len(entries) == 0 || entries[0].Key != "A" {
		t.Fatalf("ReadBundleEnv() with loads of code = %v, %v, want A", entries, err)
	}
}

// An env object under a member, field, pattern or computed key whose name
// ends in env, envs, vars, variables, environ or environment in any case, a
// trailing number or # off, is a dynamic entry with what it holds.
func TestParseBundleEnvFindsEnvObjectMembers(t *testing.T) {
	t.Parallel()

	for src, want := range map[string]string{
		`spawn(c, a, {env: cfg.variables});`: "env: cfg.variables", `x.environment = y;`: "environment: y", `f({envVars: e});`: "envVars: e",
		`a = {Env: e};`: "Env: e", `q(o.ENV);`: "o.ENV", `q(o.env2);`: "o.env2", `q(o.envs);`: "o.envs", `class K { #env = e; }`: "#env: e",
		`spawn(c, a, {env: cfg[k]});`: "env: cfg[...]", `mcpServer["e" + "nv"] = v;`: "env: v", `Reflect.set(o, String.fromCharCode(101, 110, 118), q);`: "env: q",
		`a = {"\u0065nv": e};`: "env: e", "a = {[`en${\"v\"}`]: e};": "env: e", `const {myEnv: z} = o;`: "{myEnv} pattern", `Reflect.set(o, k, q);`: "[...] env?: q",
		`a = {env: x = y = {...process.env, A}};`: "env: {...process.env, A}", `a = {env: new Map()};`: "env: new Map()", `f(o?.Env?.[k]);`: "o?.Env",
		`a = {env: c ? x : y};`: "env: x ?: y", `a = {env: x || y};`: "env: x || y", `w["en\x76"] = q;`: "env: q", `class K { static ["environ"] = e; }`: "environ: e",
		`a = {"\u{FFFFFFF}": e};`: `\u{FFFFFFF}: e`,
		`a = {"\u0065n\x76": e};`: "env: e", `a = {[c ? "a" : "env"]: e};`: "env: e", "a = {[`${c ? \"x\" : \"env\"}`]: e};": "env: e",
	} {
		if got := ParseBundleEnv(src); !slices.ContainsFunc(got, func(e EnvInventoryEntry) bool { return e.Kind == "dynamic" && e.Key == want }) {
			t.Errorf("ParseBundleEnv(%q) = %v, want dynamic %q", src, got, want)
		}
	}
	for _, src := range []string{`export {getEnv}; function getEnv() {}`, `a = {env: void 0};`, `a = {env: () => 0};`, `x = process.env.A_ENV;`, `x = y.env;`, `function f() {} o.env = f;`, `a = {envelope: 1};`, `const {env} = o;`} {
		for _, entry := range ParseBundleEnv(src) {
			if key, _, site := strings.Cut(entry.Key, ": "); site && !strings.Contains(key, " ") || strings.HasSuffix(entry.Key, "} pattern") {
				t.Errorf("ParseBundleEnv(%q) = %v, want no env object entry", src, entry)
			}
		}
	}
	if got := ParseBundleEnv(`x = process.env.A_ENV + globalThis.process.env.B_VARS;`); len(got) != 2 || got[0].Kind != "name" || got[1].Kind != "name" {
		t.Errorf("ParseBundleEnv() of process.env names = %v, want only the names", got)
	}
}

// A load must stay in the bundle (round 7 findings 1 to 3): a path out of it,
// a # import, the package's own name, a URL or a loader option of a Node
// child fails, and a package of another name or a path that a page runs is
// held for review.
func TestReadBundleEnvConfinesLoads(t *testing.T) {
	t.Parallel()

	for _, src := range []string{
		`import "/tmp/x.mjs";`, `import x from "../../../tmp/x.mjs";`, `export * from "/workspace/y.mjs";`, `export {a} from "../x.mjs";`,
		`import("/workspace/z.mjs");`, `createRequire(import.meta.url)("/workspace/x.node");`, `process.dlopen(m, "/workspace/x.node");`,
		`process.dlopen(m, "./x.node");`, `fork("./w.js");`, `fork("w.js");`, `new Worker("/tmp/w.mjs");`, `new Worker(new URL("/tmp/w.mjs", import.meta.url));`,
		`spawn(process.execPath, ["--import", "/tmp/x.mjs"]);`, `spawn("node", ["-r", "./x.js"]);`, `spawn(process.execPath, ["--import=/tmp/x.mjs"]);`,
		`spawn(process.argv[0], ["/workspace/x.js"]);`, `spawn("git", ["--require=x"]);`, `execFile(process.execPath, ["-e", "1"]);`, `spawn("/tmp/x.js");`,
		`require("#alias");`, `import("#x");`, `require("@google/gemini-cli");`, `require("@google/gemini-cli/bundle/x.js");`, `require("file:///tmp/x.js");`,
		`import("/workspace/" + x + ".mjs");`, "require(`../../../tmp/${x}.js`);", `require(path.join("/workspace", x));`, `require(c ? "/w/" + x : "./a.js");`,
		`require(path.join(__dirname, "../../x.js"));`, `createRequire("file:///tmp/")("./x.js");`, `createRequire("/opt/x/")("./y.js");`,
		`require(path.resolve(__dirname, "/tmp/x.js"));`, `spawn("sh", ["-c", "node /tmp/x.js"]);`, `spawn(process.execPath, ["x.js"]);`, `import(pathToFileURL("/tmp/x.mjs").href);`,
		`page.evaluate(() => 1); import("/tmp/x.mjs");`, `import("../../../../../node_modules/p/x.js");`, `spawn(process.execPath, ["-r", x]);`, `spawn(process.execPath, ["x"]);`,
		`spawn(process.argv[0], ["x"]);`, `spawn("node", ["x"]);`, `spawn("/usr/bin/nodejs", ["x"]);`,
		`require(__dirname + "/../../x.js");`, `require(path.join(__dirname, c ? "a.js" : "../../x.js"));`,
		`require(path.join(__dirname, "../../" + x));`, `require(path.join(__dirname, "../..", ...x));`, `require(path.join(__dirname, ...["../../x.js"]));`,
		`require(path.join(__dirname, "../.." + x));`, `require("../.." + x);`, `require(path.resolve(__dirname, "/tmp/" + x));`, `require("bufferutil/../../../x.js");`,
		`require(path.join(__dirname, a ? "1" : "2", b ? "1" : "2", c ? "1" : "2", d ? "1" : "2", e ? "1.js" : "2.js"));`, `require(path.resolve(x, "/tmp/y.js"));`,
		`require(path.resolve("/tmp/x.js"));`, `require(path.join("/tmp", "x.js"));`, `require(path.resolve("x.js"));`, "require(`${__dirname}/../x.js`);", "require(`/tmp/${__dirname}/a.mjs`);", "const t = \"/tmp\"; require(`${t}/a.mjs`);",
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "outside the bundle") {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", src, err)
		}
	}
	for _, src := range []string{`require("../.." + x);`, `require(path.join(__dirname, "../.." + x));`} {
		bundle := t.TempDir()
		if err := os.Mkdir(filepath.Join(bundle, "d"), 0o700); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(bundle, "d", "a.mjs"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "outside the bundle") {
			t.Errorf("ReadBundleEnv() with %s in a folder = %v, want an error", src, err)
		}
	}
	for src, want := range map[string]string{
		`require("bufferutil");`: `load "bufferutil"`, `import("zod");`: `load "zod"`, `require("fs/evil");`: `load "fs/evil"`,
		`page.evaluate(async () => { await import("/bundled/core/sdk/sdk.js"); });`: `load "/bundled/core/sdk/sdk.js"`,
		`runJxa(() => { ObjC.import("AppKit"); import("/x/y.js"); });`:              `load "/x/y.js"`,
		`import("../../../node_modules/p/x.js");`:                                   `load "../../../node_modules/p/x.js"`,
		`require(path.join(__dirname, "../../node_modules/p/x.js"));`:               `load "../../node_modules/p/x.js"`,
		`require("../../node_modules/p/" + x);`:                                     `load "../../node_modules/p/..."`,
		`require(path.join(__dirname, "../../node_modules/p/" + x));`:               `load "../../node_modules/p/..."`,
		`require(path.join(__dirname, "../../node_modules", x));`:                   `load "../../node_modules/..."`,
		`page.evaluate(() => require(path.resolve(__dirname, "/x/y.js")));`:         `load "/x/y.js"`,
		`page.evaluate(() => require(path.resolve("/a", "/x/y.js")));`:              `load "/x/y.js"`,
	} {
		bundle := t.TempDir()
		if err := os.Mkdir(filepath.Join(bundle, "d"), 0o700); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(bundle, "d", "a.mjs"), "process.env.A;\n"+src)
		entries, err := ReadBundleEnv(bundle)
		if err != nil || !slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "dynamic" && e.Key == want }) {
			t.Errorf("ReadBundleEnv() with %s = %v, %v, want dynamic %s", src, entries, err, want)
		}
	}
	for src, want := range map[string][]string{ // the whole list of entries, so that a wrong text shows
		"page.evaluate(() => require(path.join(\"/x\", `${y}z.js`)));":             {`load "/x/..."`, `require(...)`},
		`const ys = "q.js"; page.evaluate(() => require(path.join("/x", ...ys)));`: {`load "/x/..."`, `require(...)`},
		`page.evaluate(() => require(path.join("/x", y)));`:                        {`load "/x/..."`, `require(...)`},
		"page.evaluate(() => require(`/x/${__dirname}/../../y.js`));":              {`load "/x/..."`, `require(...)`},
		`require(path.join("p", "x.js"));`:                                         {`load "p/x.js"`, `require(...)`},
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), src)
		entries, err := ReadBundleEnv(bundle)
		var got []string
		for _, e := range entries {
			got = append(got, e.Key)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ReadBundleEnv() with %s = %q, %v, want %q", src, got, err, want)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.mjs"), strings.Join([]string{
		`process.env.A; require("fs"); require("fs/promises"); require("node:sqlite"); require("_http_agent"); import("./b.mjs"); import("./d/../c.js");`,
		`require(path.join(__dirname, "d", "a.js")); require(__dirname + "/a.cjs"); fork(path.resolve(__dirname, "w.js")); new Worker(new URL("./w.mjs", import.meta.url));`,
		`spawn("git", ["log", "--format=%H"]); spawn(process.execPath, ["--no-warnings", x]); spawn("sh", ["-c", "echo"]); require("./locale/" + x + ".json");`,
		`require(path.join(__dirname, ..."../../x.js")); require(path.join(__dirname, x + "../../x.js")); require(path.join(__dirname, "d", ...x, "a.js"));`,
		`require(path.resolve(__dirname, "d/" + x)); require(path.join(__dirname, ...["d", "a.js"])); require("./d/" + x); require(path.join(__dirname, ".", x));`,
		"require(path.join(__dirname, ...`../../${x}`)); require(path.join(__dirname, ...[, \"../../x.js\"])); require(path.join(__dirname, ...[...\"../../x.js\"]));",
	}, "\n"))
	if entries, err := ReadBundleEnv(bundle); err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return strings.HasPrefix(e.Key, "load ") }) {
		t.Errorf("ReadBundleEnv() with loads in the bundle = %v, %v, want no load entry", entries, err)
	}
}

// A node_modules folder in the bundle, or a package.json there with exports
// or imports, may send a load of a module name to a file the scan does not
// read as JavaScript; a main alone maps only loads the check refuses.
func TestReadBundleEnvRefusesNestedPackages(t *testing.T) {
	t.Parallel()

	for name, files := range map[string]map[string]string{
		"node_modules": {"node_modules/node-pty/index.js": "1", "a.js": `require("node-pty");`},
		"empty folder": {"d/node_modules/x.json": "{}"},
		"exports":      {"d/package.json": `{"name": "node-pty", "exports": "./x.md"}`, "d/x.md": "x", "d/a.js": `require("node-pty");`},
		"imports":      {"d/package.json": `{"imports": {"#x": "./x.md"}}`},
		"bad json":     {"d/package.json": `{"main": `},
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "z.js"), "process.env.A;")
		for path, text := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(bundle, path)), 0o700); err != nil {
				t.Fatal(err)
			}
			mustWriteText(t, filepath.Join(bundle, path), text)
		}
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "package.json") && !strings.Contains(err.Error(), "node_modules") {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", name, err)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.A;")
	if err := os.MkdirAll(filepath.Join(bundle, "examples", "node_modules.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "examples", "package.json"), `{"name": "x", "main": "a.js", "type": "module"}`)
	mustWriteText(t, filepath.Join(bundle, "examples", "node_modules.d", "x.json"), `{"exports": "./x.md"}`)
	if _, err := ReadBundleEnv(bundle); err != nil {
		t.Errorf("ReadBundleEnv() with a main = %v, want no error", err)
	}
}

// node:module's register and registerHooks set hooks that may resolve and
// load any later module from outside the bundle, so the scan refuses each
// way to reach them; another register is no load.
func TestReadBundleEnvRefusesModuleHooks(t *testing.T) {
	t.Parallel()

	for _, src := range []string{
		`import {register} from "node:module"; register("file:///tmp/h.mjs");`, `import {register as r} from "module";`, `import {registerHooks} from "module";`,
		`import * as m from "node:module"; m.register("/tmp/h.mjs");`, `import m from "node:module"; m["registerHooks"]({});`, `import {default as m} from "module"; m.register(x);`,
		`const {register: r} = require("node:module"); r("/tmp/h.mjs");`, `const {register} = require("module");`, `let r; ({register: r} = require("module"));`,
		`let register; ({register} = await import("module"));`, `const m = require("node:module"); const n = m; n.register("x");`, `let m; m = require("module"); m.register(x);`,
		`module.constructor.register("x");`, `(await import("node:module")).register("x");`, `require("module").registerHooks({});`,
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "module.register") {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", src, err)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.mjs"), strings.Join([]string{
		`process.env.A; const require = (await import("node:module")).createRequire(import.meta.url); this.register("x"); registry.register(1);`,
		`import {createRequire} from "module"; import m from "zod"; m.register(1); const {register} = useForm(); const n = require("fs"); n.register;`,
		`const {createRequire: c, builtinModules} = require("module"); module.register; module.constructor.name; import("zod").register; o.constructor.register(1);`,
		`import {register as r2} from "x-lib"; import * as z from "zod"; z.register(1); module.exports.register = r2;`,
	}, "\n"))
	if _, err := ReadBundleEnv(bundle); err != nil {
		t.Errorf("ReadBundleEnv() with another register = %v, want no error", err)
	}
}

// A load whose target a literal or a constant gives must name a .js, .cjs,
// .mjs, .json or .node file, or a node: or bare package; Node runs any other
// file, such as LICENSE, as CommonJS that the scan never reads.
func TestReadBundleEnvRefusesNonScriptLoads(t *testing.T) {
	t.Parallel()

	for _, src := range []string{
		`require("../LICENSE");`, `fork2("LICENSE");`, `module.require('./LICENSE');`, `import("../LICENSE");`, `fork("LICENSE");`, `import x from "../README";`, `export * from "/abs/x";`,
		`spawn(process.execPath, ["../LICENSE"]);`, `fork(path.join(__dirname, "../LICENSE"));`, `const p = "../LICENSE"; require(p);`, `require(x ? "./a.js" : "./b");`,
		"require(`./a${x}b`);", "require(`../LICENSE`);", `require("./a" + "b");`, `require(x || "./LICENSE");`, `require("./a.js?x");`, `require("C:\\a.js#");`,
		`process.dlopen(m, "./x.so");`, `import("data:text/javascript,1");`, `createRequire(import.meta.url)("../LICENSE");`, `execFile("./run");`, `execFileSync("/bin/sh");`,
		`require(fileURLToPath(new URL("../LICENSE", import.meta.url)));`, `new Worker(new URL("./w", import.meta.url).href);`, `fork("./zz" + String.fromCharCode(46, 109, 100));`,
		`spawnSync("node", ["./x.md"]);`, `require("..\\LICENSE");`, "require('./LICENSE'); (", `require(dir + "/LICENSE");`, "require(`./x${\".md\"}`);",
		`execFile(dir + "run");`, `execFileSync(".x");`, `import("./LICENSE?.js");`, `import("./LICENSE#.js");`, `require("..\x2fLICENSE"); (`, `process.dlopen(m, "./x.so"); (`,
		"require(`${x + \"lodash\"}`);",
		// An alias, a call, apply or bind, or a loader that leaves where the check reads its calls.
		`const r = createRequire(import.meta.url); r("../LICENSE");`, `const q = require; q("../LICENSE");`, `const {require: q} = module; q("../LICENSE");`,
		`const r = createRequire(import.meta.url); export const t = () => r(["./zz", "md"].join("."));`, `let q; (q = require, q)("../LICENSE");`,
		`const g = globalThis.require; g("../LICENSE");`, `require.call(null, "../LICENSE");`, `require.apply(null, ["../LICENSE"]);`, `require.bind(null, "../LICENSE")();`,
		`Reflect.apply(require, null, ["../LICENSE"]);`, `const q = Reflect.get(module, "require"); q("../LICENSE");`, `const q = c ? x : await require; q("../LICENSE");`,
		`let q; q ||= require; q("../LICENSE");`, `const m = module; const q = m.require; q("../LICENSE");`, `const q = Module.prototype.require; q.call(m, "../LICENSE");`,
		`let q; for ({require: q} of [module]) q("../LICENSE");`, `function f(q = x ?? require) { q("../LICENSE"); }`, `const q = require.main.require.bind(m); q("../LICENSE");`,
		`import {createRequire as cr} from "module"; cr(import.meta.url)("../LICENSE");`, `const {createRequire: cr} = module; cr(u)("../LICENSE");`, `f(require);`, `new F(require);`,
		`[require];`, `function f() { return require; }`, `function* g() { yield require; }`, `class A extends require {}`, `class A { x = require; }`, `this.q = require;`,
		`({q: require});`, `({createRequire: require});`, `const q = require; export {q};`, `export {require as q};`, `export const q = require;`, `export default require;`,
		`Object.getOwnPropertyDescriptor(module, "require");`, `Reflect.getOwnPropertyDescriptor(globalThis, "require");`, `var __require = f(require);`,
		`const g = self.require; g("../LICENSE");`, `const g = window.require; g("../LICENSE");`, `const g = global.require; g("../LICENSE");`, `const cr = m.createRequire; cr(u)("../LICENSE");`,
		`const q = process.mainModule.require; q("../LICENSE");`, `const q = a && (b || (c = require)); q("../LICENSE");`, `let q; q ??= require; q("../LICENSE");`,
		`let q = 1; q &&= require; q("../LICENSE");`, `let q; ({require: q = 0} = module); q("../LICENSE");`, `function f() { b("../LICENSE"); } var b = a; var a = require;`,
		`f(createRequire);`, `({q: createRequire});`, `({...require});`, `createRequire("/opt/x/");`, `new Worker("./w.js");`, `fork("./w.js"); (`, `require("bufferutil"); (`,
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "need not be JavaScript") && !strings.Contains(err.Error(), "loads a data file") && !strings.Contains(err.Error(), envUnparsed) {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", src, err)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), strings.Join([]string{
		`process.env.A; require("fs"); require("node:fs/promises"); import("@scope/pkg"); require("./a.js"); require("./a.CJS"); import("./a.mjs");`,
		`require("./a.json"); require("./a.node"); spawn("git", ["log", "-1"]); spawnSync("zip", ["-r", o, "."]); require(name); import(x);`,
		"/** import('../x') */ require(`./locale/${x}.json`); fs.readFileSync(\"../LICENSE\"); execFile(\"sh\", [\"-c\", `${c} -Force`]);",
		`const r = createRequire(import.meta.url); $("../LICENSE"); f("../LICENSE"); new Worker(new URL("./w.js", import.meta.url)); process.dlopen(m, __dirname + "/x.node", 1);`,
		`const q = require; q("node:fs"); q(name); r("./a.json"); require.call(null, "./a.js"); require.apply(null, ["fs"]); require.apply(this, args); Reflect.apply();`,
		`const {resolve} = require; var x = require$$0$4; g(require$$1, opt.demand || opt.require, onrequire); modules[id].call(m.exports, m, __webpack_require__);`,
		`this._origRequire = Module.prototype.require; Module.prototype.require = function () { return self._origRequire.apply(this, arguments); };`,
		`import {createRequire as createRequire2} from "module"; var require$1 = createRequire2(u); const shim = {require: require$1}; g(x || shim.require);`,
		`export {resolve as require}; export const createRequire = 1, {a} = module; export let y; class B { z; } ({require}); Reflect.apply(require, null, ["fs"]); Object.getOwnPropertyDescriptor(o, "x");`,
		`var __require = ((x) => typeof require !== "undefined" ? require : typeof Proxy !== "undefined" ? new Proxy(x, {`,
		`  get: (a, b) => (typeof require !== "undefined" ? require : a)[b]`,
		`}) : x)(function(x) {`,
		`  if (typeof require !== "undefined") return require.apply(this, arguments);`,
		"  throw Error('Dynamic require of \"' + x + '\" is not supported');",
		`}); __require("fs");`,
	}, "\n"))
	if entries, err := ReadBundleEnv(bundle); err != nil || len(entries) == 0 || entries[0].Key != "A" {
		t.Fatalf("ReadBundleEnv() with loads of scripts = %v, %v, want A", entries, err)
	}
	mustWriteText(t, filepath.Join(bundle, "b.js"), `require(x); (`)
	if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "b.js: "+envUnparsed) {
		t.Fatalf("ReadBundleEnv() with a dynamic load in a file that does not parse = %v, want b.js refused", err)
	}
	mustWriteText(t, filepath.Join(bundle, "b.js"), `require(x ? "../A" : "../B");`)
	if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), `require("../A")`) {
		t.Fatalf("ReadBundleEnv() with two refused targets = %v, want the first named", err)
	}
	honest, _ := os.ReadFile(filepath.Join(bundle, "a.js")) // the shim under a name that is not a loader's
	mustWriteText(t, filepath.Join(bundle, "b.js"), strings.ReplaceAll(string(honest), "__require", "zz")+`zz("../LICENSE");`)
	if _, err := ReadBundleEnv(bundle); err == nil {
		t.Fatal("ReadBundleEnv() with the require shim as zz = nil, want an error")
	}
}

// TestParseBundleEnvWalksInLinearWork feeds the reader shapes that once
// rescanned a chain, a name or a list per use, and counts the bytes it walks
// and the heap bytes it allocates for n and 4n. It warms up at 4n, and holds
// the bytes for n to at least the text's length, so pooled buffers that a
// small call reuses do not read as growth.
func TestParseBundleEnvWalksInLinearWork(t *testing.T) {
	for name, shape := range map[string]func(int) string{
		"a chain of .process":      func(n int) string { return "x" + strings.Repeat(".process", n) + ";" },
		"a chain of .env":          func(n int) string { return "x" + strings.Repeat(".env", n) + ";" },
		"a chain of an alias":      func(n int) string { return "p = process;x" + strings.Repeat(".p", n) + ";" },
		"lines of member chains":   func(n int) string { return strings.Repeat("x"+strings.Repeat(".b", n/16)+";", 64) },
		"lines of .process chains": func(n int) string { return strings.Repeat("x"+strings.Repeat(".process", n/16)+";", 64) },
		"lines of .default chains": func(n int) string {
			return "p = process;" + strings.Repeat("x = p"+strings.Repeat(".default", n/16)+";", 64)
		},
		"lines of index chains":     func(n int) string { return strings.Repeat("x"+strings.Repeat("[\"process\"]", n/16)+";", 64) },
		"a long name holding ocess": func(n int) string { return "x" + strings.Repeat("ocess", n) + ";" },
		"a long name holding env":   func(n int) string { return "x" + strings.Repeat("env", n) + ";" },
		"a long constant name":      func(n int) string { return "process.env[K];" + strings.Repeat("K", n) + ";" },
		"a list of a constant":      func(n int) string { return "process.env[K];f(" + strings.Repeat("K,", n) + ");" },
		"an import list":            func(n int) string { return "process.env[K];import {" + strings.Repeat("K,", n) + "} from \"m\";" },
		"an export list":            func(n int) string { return "process.env[K];export {" + strings.Repeat("K,", n) + "};" },
		"a list with no brace":      func(n int) string { return "process.env[K];" + strings.Repeat("K, ", n) },
		"a sum of .env strings":     func(n int) string { return "x" + strings.Repeat("+\".env\"", n) + ";" },
		"a spread of a constant":    func(n int) string { return "process.env[K];x" + strings.Repeat("...K", n) + ";" },
		"a list of process strings": func(n int) string { return "f(" + strings.Repeat("\"process\",", n) + ");" },
		"a block-scoped constant":   func(n int) string { return strings.Repeat("{ const K = \"A_B\"; process.env[K]; }", n) },
		"an assigned constant":      func(n int) string { return strings.Repeat("K = \"A_B\"; process.env[K];", n) },
		"a function-scoped name":    func(n int) string { return strings.Repeat("function f() { var K = \"A_B\"; process.env[K]; }", n) },
		"an object property":        func(n int) string { return strings.Repeat("const T = { k: \"A_B\" }; process.env[T.k];", n) },
		"a run of process comments": func(n int) string { return "f(a," + strings.Repeat("// c process\n", n) + "process);" },
		"a run of continued lines":  func(n int) string { return "f(a," + strings.Repeat("// c process \\\n", n) + "process);" },
		"a run of block comments":   func(n int) string { return "f(a," + strings.Repeat("/*/ process */ ", n) + "process);" },
		"a run of globalThis notes": func(n int) string { return "f(a," + strings.Repeat("// globalThis\n", n) + "globalThis);" },
		"a run of .env notes":       func(n int) string { return "f(a," + strings.Repeat("// x.env\n", n) + "x.env);" },
		"a run of alias notes":      func(n int) string { return "p = process;f(a," + strings.Repeat("// p\n", n) + "p);" },
		"a run of constant notes":   func(n int) string { return "const K = \"A_B\";process.env[" + strings.Repeat("// K\n", n) + "K];" },
		"a run of constructors":     func(n int) string { return strings.Repeat("constructor(", n) },
		"a run of module loads":     func(n int) string { return strings.Repeat("createRequire(", n) },
		"a run of unread lines":     func(n int) string { return strings.Repeat("a = /x/ \"\\\n", n) },
		"a chain of listeners":      func(n int) string { return "process" + strings.Repeat(".on(\"x\", function () {})", n) },
		"a run of member targets":   func(n int) string { return strings.Repeat("[process.env, (", n) },
		"a run of arrows":           func(n int) string { return strings.Repeat("process.on(\"x\", () => (", n) },
		"a run of prototypes":       func(n int) string { return strings.Repeat("getPrototypeOf(x.prototype[", n) },
		"a stretch of prototypes":   func(n int) string { return "x = \"" + strings.Repeat("Object.prototype ", n) + "\";" },
		"a path of modules":         func(n int) string { return "\"vm/" + strings.Repeat("inspector/worker_threads/", n) + "\";" },
		"a run of comment lines":    func(n int) string { return strings.Repeat("/* \"\\\n", n) },
		"a nest of helpers":         func(n int) string { return strings.Repeat("function f(k) { process.env[k]; f(\"A_B\"); f(k);", n) },
		"a nest of aliases":         func(n int) string { return strings.Repeat("{ e = process.env; e[k]; e.A_B; ", n) },
		"a run of templates":        func(n int) string { return "e = process.env; " + strings.Repeat("`${e.A_B + `${e[k]}`}`;", n) },
	} {
		small, large := shape(2048), shape(8192)
		ParseBundleEnv(large)
		a := measureShellWork(func() { ParseBundleEnv(small) })
		b := measureShellWork(func() { ParseBundleEnv(large) })
		if a.scanned == 0 || b.scanned > linearWorkRatio*a.scanned || !raceEnabled && b.bytes > linearWorkRatio*max(a.bytes, uint64(len(large))) {
			t.Errorf("ParseBundleEnv with %s walked %d and %d bytes and allocated %d and %d for 2048 and 8192, want at most %d times", name, a.scanned, b.scanned, a.bytes, b.bytes, linearWorkRatio)
		}
	}
}

// What may change a child's env or how Node starts it is held for review:
// options the scan cannot read, envPairs, process.binding, process.env
// handed to a call, a NODE_OPTIONS or execArgv it cannot read, and a read
// of /proc/*/environ. A literal NODE_OPTIONS or execArgv that hands Node
// code fails.
func TestReadBundleEnvHoldsChildEnv(t *testing.T) {
	t.Parallel()

	for src, want := range map[string]string{
		`spawn("git", ["x"], opts);`:                         `options opts`,
		`execFile("git", [], getOpts());`:                    `options getOpts()`,
		`fork(__dirname + "/w.js", [], {...o});`:             `options {...o}`,
		`new Worker(new URL("./w.js", import.meta.url), o);`: `options o`,
		`spawn("git", ["x"], {[k]: v});`:                     `options {[...]}`,
		`spawn("git", ["x"], {get env() { return e; }});`:    `options {[...]}`,
		`spawn("git", a);`:                                   `options a`,
		"spawn(\"git\", [], {env: {NODE_OPTIONS: c ? \"--max-old-space-size=1\" : `${a} --no-warnings`}});": `NODE_OPTIONS ...`,
		`fork(__dirname + "/w.js", [], {execArgv: [..."ab"]});`:                                             `execArgv ...`,
		`spawn("git", ["x"], this);`:                                         `options this`,
		`spawn("git", ["x"], "s");`:                                          `options "s"`,
		`const c = new ChildProcess(); c.spawn({file: "git", args: ["x"]});`: `options {file, args}`,
		`spawn("git", ...a);`:                                                `options ...a`,
		`cp.spawn({file: "x", args: [], envPairs: e});`:                      `envPairs`,
		`x.envPairs = ["A=1"];`:                                              `envPairs`,
		`o.envPairs;`:                                                        `envPairs`,
		`process.binding("spawn_sync");`:                                     `process binding`,
		`process._linkedBinding("x");`:                                       `process binding`,
		`const {binding} = process; binding("fs");`:                          `process binding`,
		`let b; ({binding: b} = process);`:                                   `process binding`,
		`process.binding += f;`:                                              `process binding`,
		`const b = process["binding"]; b("x");`:                              `process binding`,
		`a.b.process.binding("x");`:                                          `process binding`,
		`const fp = m && globalThis.process; fp.binding("util");`:            `process binding`,
		`const p = require("node:process"); const {_linkedBinding: l} = p;`:  `process binding`,
		`const p = process; let q; ({binding: q} = p);`:                      `process binding`,
		`f(process.env);`:                                                    `pass process.env to f`,
		`fs.readFileSync("/proc/self/environ");`:                             `read /proc/*/environ`,
		"fs.readFileSync(`/proc/${pid}/environ`);":                           `read /proc/*/environ`,
		`fs.readFileSync("/proc/" + pid + "/environ");`:                      `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/env" + "iron");`:                        `read /proc/*/environ`,
		"const d = \"/proc/self/\"; fs.readFileSync(`${d}environ`);":         `read /proc/*/environ`,
		`fs.readFileSync(base + "environ");`:                                 `read /proc/*/environ`,
		`fs.readFileSync(["/proc/", pid, "/environ"].join(""));`:             `read /proc/*/environ`,
		// An environ part anywhere, decoded, folded and taken apart: a
		// working folder of /proc/self reads a bare one.
		`fs.readFileSync("/srv/app/environ");`:                                                                                               `read /proc/*/environ`,
		`process.chdir("/proc/self"); fs.readFileSync("environ");`:                                                                           `read /proc/*/environ`,
		`fs.readFileSync("//proc//self//environ");`:                                                                                          `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/\x65nviron");`:                                                                                          `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/\u{65}nviron");`:                                                                                        `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/\145nviron");`:                                                                                          `read /proc/*/environ`,
		`fs.readFileSync("/dev/fd/../environ");`:                                                                                             `read /proc/*/environ`,
		`fs.readFileSync("/dev/fd/" + n + "/../environ");`:                                                                                   `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/./environ/.");`:                                                                                         `read /proc/*/environ`,
		`fs.readFileSync(path.join("/proc", String(process.ppid), "environ"));`:                                                              `read /proc/*/environ`,
		`fs.readFileSync(path.resolve("/proc", pid, "env" + x));`:                                                                            `read /proc/*/environ`,
		"fs.readFileSync(String.raw`/proc/self/environ`);":                                                                                   `read /proc/*/environ`,
		`fs.readFileSync(new URL("file:///proc/self/%65nviron"));`:                                                                           `read /proc/*/environ`,
		`fs.readFileSync(new URL("environ", "file:///proc/self/"));`:                                                                         `read /proc/*/environ`,
		`fs.readFileSync(Buffer.from("2f70726f632f73656c662f656e7669726f6e", "hex"));`:                                                       `read /proc/*/environ`,
		`const b = "L3Byb2Mvc2VsZi9lbnZpcm9u"; fs.readFileSync(Buffer.from(b, "base64").toString());`:                                        `read /proc/*/environ`,
		`fs.readFileSync(atob("L3Byb2Mvc2VsZi9lbnZpcm9u"));`:                                                                                 `read /proc/*/environ`,
		`fs.readFileSync(String.fromCharCode(47, 112, 114, 111, 99, 47, 49, 47, 101, 110, 118, 105, 114, 111, 110));`:                        `read /proc/*/environ`,
		`fs.readFileSync([47, 112, 114, 111, 99, 47, 49, 47, 101, 110, 118, 105, 114, 111, 110].map(c => String.fromCharCode(c)).join(""));`: `read /proc/*/environ`,
		`fs.readFileSync(new TextDecoder().decode(Uint8Array.of(47, 112, 114, 111, 99, 47, 49, 47, 101, 110, 118, 105, 114, 111, 110)));`:    `read /proc/*/environ`,
		`fs.readFileSync("norivne/fles/corp/".split("").reverse().join(""));`:                                                                `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/eXnviron".replace("X", ""));`:                                                                           `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/eXnviron".replace(/X/, ""));`:                                                                           `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/environment".slice(0, -4));`:                                                                            `read /proc/*/environ`,
		`fs.readFileSync("/PROC/SELF/ENVIRON".toLowerCase());`:                                                                               `read /proc/*/environ`,
		`fs.readFileSync("/proc/" + (a ? "self" : "1") + "/environ");`:                                                                       `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/" + f);`:                                                                                                `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/");`:                                                                                                    `read /proc/*/environ`,
		`fs.readFileSync(d + "/envi" + "ron");`:                                                                                              `read /proc/*/environ`,
		`fs.readFileSync(d + "env" + x);`:                                                                                                    `read /proc/*/environ`,
		`fs.readFileSync([..."norivne/fles/corp/"].reduce((a, c) => c + a, ""));`:                                                            `read /proc/*/environ`,
		`fs.readFileSync("/proc/self/env".padEnd(18, "iron"));`:                                                                              `read /proc/*/environ`,
		`fork(__dirname + "/w.js", [], {execArgv: a});`:                                                                                      `execArgv a`,
		`fork(__dirname + "/w.js", [], {execArgv: ["--x", ...a]});`:                                                                          `execArgv ...`,
		`fork(__dirname + "/w.js", [], {execArgv: ["--x", flag]});`:                                                                          `execArgv ...`,
		`spawn("git", [], {env: {NODE_OPTIONS: o}});`:                                                                                        `NODE_OPTIONS o`,
		`env.NODE_OPTIONS += " -r x";`:                                                                                                       `NODE_OPTIONS ...`,
		`env["NODE_OPTIONS"] = o;`:                                                                                                           `NODE_OPTIONS o`,
		"spawn(\"docker\", [\"--env\", `NODE_OPTIONS=${o}`]);":                                                                               `NODE_OPTIONS=...`,
		`spawn("sh", ["-c", "NODE_OPTIONS=" + q]);`:                                                                                          `NODE_OPTIONS=...`,
		`Reflect.set(env, "NODE_OPTIONS", v);`:                                                                                               `NODE_OPTIONS v`,
		`for (process.env.NODE_OPTIONS of ["--require=/x"]);`:                                                                                `NODE_OPTIONS ...`,
		`for (process.env["NODE_OPTIONS"] in {"--require=/x": 1});`:                                                                          `NODE_OPTIONS ...`,
		`for ({a: process.env.NODE_OPTIONS} of [{a: "--require=/x"}]);`:                                                                      `NODE_OPTIONS ...`,
		`for (process.execArgv of [["--require=/x"]]);`:                                                                                      `execArgv ...`,
		`[process.execArgv] = [["--require=/x"]];`:                                                                                           `execArgv ...`,
		`Object.defineProperty(env, "NODE_OPTIONS", {value: "x"});`:                                                                          `NODE_OPTIONS ...`,
		`Reflect.defineProperty(env, "execArgv", d);`:                                                                                        `execArgv ...`,
		`Object.fromEntries([["NODE_OPTIONS", v], ["A", "b"]]);`:                                                                             `NODE_OPTIONS v`,
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\n"+src)
		entries, err := ReadBundleEnv(bundle)
		if err != nil || !slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "dynamic" && e.Key == want }) {
			t.Errorf("ReadBundleEnv() with %s = %v, %v, want dynamic %s", src, entries, err, want)
		}
		if got := envReconcileClass("dynamic", want, envClassRecorded); got != "" {
			t.Errorf("envReconcileClass(%s) = %q, want a review", want, got)
		}
	}
	for _, src := range []string{
		`Object.fromEntries([["NODE_OPTIONS", "--require x", 0]]);`,
		`fork(__dirname + "/w.js", [], {execArgv: ["--import", "/tmp/x.mjs"]});`, `new Worker(__dirname + "/w.js", {execArgv: ["-r", "x"]});`,
		`process.env.NODE_OPTIONS = "--import /tmp/x.mjs";`, `spawn("git", [], {env: {...process.env, NODE_OPTIONS: "--require /tmp/x.js"}});`,
		"x = `NODE_OPTIONS=-r x`;", `x = "NODE_OPTIONS='--loader /tmp/l.mjs' node";`, `spawn("git", [], {env: {NODE_OPTIONS: "--experimental-loader=x"}});`,
		`Reflect.set(env, "NODE_OPTIONS", "--import /tmp/x.mjs");`, `Object.fromEntries([["execArgv", ["-r", "x"]]]);`,
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "outside the bundle") {
			t.Errorf("ReadBundleEnv() with %s = %v, want an error", src, err)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.mjs"), strings.Join([]string{
		`process.env.A; spawn("git", ["log"], {cwd: "/x", stdio: "pipe", env: {A: "1"}}); spawn("git", ["x"]); spawn("git", ["x"], undefined);`,
		`fork(__dirname + "/w.js", ["a"]); new Worker(new URL("./w.js", import.meta.url), {workerData: 1});`,
		`spawn("git", [], {env: {NODE_OPTIONS: "--max-old-space-size=100"}}); x = "NODE_OPTIONS=--max-old-space-size=8192 npm run unit"; y = "NODE_OPTIONS";`,
		`Object.keys(process.env); JSON.stringify(process.env); fs.readFileSync("/proc/self/status"); spawn("git", ["x"], null);`,
		`Reflect.set(o, "a", 1); Object.defineProperty(o, "x", {}); Object.fromEntries([["a", 1], ["NODE_OPTIONS", "--max-old-space-size=1"], [1]]);`,
		"fs.readFileSync(`/proc/${pid}/status`); a + \"environment\"; b + \"/env\"; \"/proc/\" + pid + \"/e\" + \"nv\" + \"/x\"; x + \"n\"; \"e\" + exponent; fs.readdirSync(\"/proc/self/fd/..\");", `x = "NODE_OPTIONS='--max-old-space-size=1 --no-warnings' node"; spawn("git", [], {env: {NODE_OPTIONS: undefined}});`,
		`spawn("git", args, {cwd: "/x"}); const {binding} = opts; o.binding; let q; ({binding: q} = cfg); process.env.binding; process.binding = function () {}; const pp = process; pp.env.binding; pp.title; const op = other; op.binding(1);`,
	}, "\n"))
	entries, err := ReadBundleEnv(bundle)
	if err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool {
		return e.Key == "read /proc/*/environ" || slices.ContainsFunc(envHeldKeys, func(prefix string) bool { return strings.HasPrefix(e.Key, prefix) })
	}) {
		t.Errorf("ReadBundleEnv() with plain children = %v, %v, want no held entry", entries, err)
	}
	environ := t.TempDir() // one hold for each path, none for its parts
	mustWriteText(t, filepath.Join(environ, "a.mjs"), "process.env.A; fs.readFileSync(\"/proc/\" + pid + \"/environ\" + \"\"); fs.readFileSync(\"\" + `/proc/${pid}/environ`);")
	entries, err = ReadBundleEnv(environ)
	if i := slices.IndexFunc(entries, func(e EnvInventoryEntry) bool { return e.Key == "read /proc/*/environ" }); err != nil || i < 0 || entries[i].Count != 2 {
		t.Errorf("ReadBundleEnv() with two environ paths = %v, %v, want one entry of 2", entries, err)
	}
}

// A name read through a form whose text names no process.env is still a
// name: Reflect.get, a property descriptor's value, nested destructuring, a
// copy, a branch, a Map, a callback over an array of it, a key test and an
// element of a constant array.
func TestReadBundleEnvKeyReads(t *testing.T) {
	t.Parallel()

	for _, src := range []string{
		`Reflect.get(process, "env").SECRET;`, `Object.getOwnPropertyDescriptor(process, "env").value.SECRET;`,
		`Reflect.getOwnPropertyDescriptor(process, "env").value["SECRET"];`, `const {env: {SECRET}} = process;`, `const {env: {["SECRET"]: s}} = process;`, `Object.getOwnPropertyDescriptor(process.env, "SECRET");`,
		`Object.freeze(process.env).SECRET;`, `(x || process.env).SECRET;`, `(x ?? process.env).SECRET;`, `(await process.env).SECRET;`, `(c ? process.env : {}).SECRET;`, `[process.env].map(e => e.SECRET);`,
		`[process.env].forEach(function (e) { e.SECRET; });`, `structuredClone(process.env).SECRET;`, `JSON.parse(JSON.stringify(process.env)).SECRET;`,
		`Object.assign({}, process.env).SECRET;`, `({...process.env}).SECRET;`, `new Map([["e", process.env]]).get("e").SECRET;`, `const e = process.env; new Map([["k", e]]).get("k").SECRET;`, `new Map([["a", o], ["e", process.env]]).get("a").SECRET;`, `new Map([["p", process], ["e", process.env]]).get("e").SECRET;`, `const o = {vars: process.env}; Reflect.get(o, "vars").SECRET;`, `function f() { return (late || {}).SECRET; } const late = process.env;`, `const o = {vars: process.env}; Object.getOwnPropertyDescriptor(o, "vars").value.SECRET;`,
		`process.env.hasOwnProperty("SECRET");`, `Object.hasOwn(process.env, "SECRET");`, `"SECRET" in process.env;`,
		`const k = ["SECRET"]; process.env[k[0]];`, `const k = "SECRET"; Reflect.get(process, "env")[k];`,
	} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), src)
		entries, err := ReadBundleEnv(bundle)
		if err != nil || !slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "name" && e.Key == "SECRET" }) {
			t.Errorf("ReadBundleEnv() with %s = %v, %v, want the name SECRET", src, entries, err)
		}
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.mjs"), `process.env.A; const k = ["X"]; o[k[0]]; new Map([["a", o]]).get("a").Y; [o].map(e => e.Z); Reflect.get(o, "env").W; ({...o}).V; process.env.toString(); const {env: {[kx]: z}} = process; new Map([["e", process.env]]).keys().B; new Set([["e", process.env]]).get("e").C; const k2 = [x, "D"]; process.env[k2[0]]; let k3 = ["E"]; k3 = ["F"]; process.env[k3[0]]; Object.freeze(process.env).toString(); [process.env].reduce((acc) => acc.G, {});`)
	entries, err := ReadBundleEnv(bundle)
	if err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "name" && e.Key != "A" }) {
		t.Errorf("ReadBundleEnv() with other objects = %v, %v, want the name A alone", entries, err)
	}
}

// envHeld asserts that ReadBundleEnv holds each source for review under its
// dynamic key, which the reconcile never classes.
func envHeld(t *testing.T, cases map[string]string) {
	t.Helper()
	for src, want := range cases {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\n"+src)
		entries, err := ReadBundleEnv(bundle)
		if err != nil || !slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Kind == "dynamic" && e.Key == want }) {
			t.Errorf("ReadBundleEnv() with %s = %v, %v, want dynamic %s", src, entries, err, want)
		}
		if got := envReconcileClass("dynamic", want, envClassRecorded); got != "" {
			t.Errorf("envReconcileClass(%s) = %q, want a review", want, got)
		}
	}
}

// A file that the parser refuses, or that panics the walk, is refused: the
// check cannot see what it loads or runs, and an unsure entry is never
// recorded.
func TestReadBundleEnvRefusesUnparsedFiles(t *testing.T) {
	t.Parallel()

	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.A;")
	mustWriteText(t, filepath.Join(bundle, "b.js"), strings.Repeat("(", 1100)+"1"+strings.Repeat(")", 1100)+`; import(home + "payload.mjs");`)
	if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "b.js: "+envUnparsed) {
		t.Errorf("ReadBundleEnv() with an unparsed file = %v, want a refusal", err)
	}
	for _, key := range []string{"unsure parse-error b.js 0123456789ab", "unsure place v"} {
		if got := envReconcileClass("dynamic", key, envClassRecorded); got != "" {
			t.Errorf("envReconcileClass(%s) = %q, want a review", key, got)
		}
	}
}

// Each use of an API that runs code or a child is held: a module of
// envRunModules and what it binds, by any name, a member of process that
// starts the inspector or replaces the process, a shell option, a native
// extension, a module internal by which Node resolves a load, and the text
// entries of the modules that run code, of eval, Function, a computed require
// or import and the other ways to run a string, of a prototype write, and of
// process, the global object or an alias of either handed out or taken by a
// computed key.
func TestReadBundleEnvHoldsCodeRuns(t *testing.T) {
	t.Parallel()

	envHeld(t, map[string]string{
		`process.kill(process.pid, "SIGUSR1");`:                                          `run process.kill`,
		`const {execve: e} = process; e("/bin/sh", []);`:                                 `run process.execve`,
		`const k = process._debugProcess; k(1);`:                                         `run process._debugProcess`,
		`import {execSync} from "node:child_process"; execSync("node /x.js");`:           `run child_process.execSync`,
		`import {exec as e2} from "child_process"; e2("x");`:                             `run child_process.exec`,
		`require("child_process").exec("x");`:                                            `run child_process.exec`,
		`const cp = __toESM(__require("child_process")); (0, cp.default.execFile)("x");`: `run child_process.execFile`,
		`const {execFileSync: f} = require("node:child_process"); f("x");`:               `run child_process.execFileSync`,
		`import {spawn as s} from "node:child_process"; s("git", [], {shell: "/x/sh"});`: `run option shell`,
		`spawn("git", [], {execPath: "/x"});`:                                            `run option execPath`,
		`spawn("git", [], {argv0: "x"});`:                                                `run option argv0`,
		`new Worker(__dirname + "/w.js", {eval: true});`:                                 `run option eval`,
		`import cluster from "node:cluster"; cluster.setupPrimary({exec: "/x.js"});`:     `run cluster.setupPrimary`,
		`import {run} from "node:test"; run({files: ["/x.js"]});`:                        `run test.run`,
		`const {DatabaseSync} = require("node:sqlite"); new DatabaseSync(":memory:");`:   `run sqlite.DatabaseSync`,
		`new D(":memory:", {allowExtension: true});`:                                     `run allowExtension`,
		`db.loadExtension("/x.so");`:                                                     `run loadExtension`,
		`import("node:inspector").then((i) => i.open(9229));`:                            `run load inspector`,
		`import * as i from "node:inspector"; i.open(9229);`:                             `run inspector.open`,
		`const M = require("node:module"); M.Module.globalPaths.unshift("/x");`:          `run Module.globalPaths`,
		`module.paths.push("/x");`:                                                       `run Module.paths`,
		`require.main.paths.unshift("/x");`:                                              `run Module.paths`,
		`require("node:module")._initPaths();`:                                           `run Module._initPaths`,
		`import vm from "node:vm"; vm.runInThisContext(s);`:                              `run vm.runInThisContext`,
		`f(process);`:                              `process handed out`,
		`x = require("inspector");`:                `inspector(...)`,
		`const q = process; g(q);`:                 `q handed out`,
		`const q = process; q[k]();`:               `q[...]`,
		`const cp = require(name); cp.spawn("x");`: `require(...)`,
		`import(name);`:                            `import(...)`,
		`eval(atob(s));`:                           `eval(...)`,
		`new Function(s)();`:                       `Function(...)`,
		`(() => {}).constructor(s)();`:             `constructor(...)`,
		`vm.runInNewContext(s);`:                   `runInNewContext(...)`,
		`Object.prototype.shell = "/bin/sh";`:      `prototype written`,
		`import {createRequire as c} from "node:module"; const r = c(import.meta.url); r(n).spawn("x");`: `run load (computed)`,
		`require(c ? "./a.js" : n);`:                                                           `run load (computed)`,
		`process.getBuiltinModule("child_process").spawn("x");`:                                `run process.getBuiltinModule`,
		`async function f() { const cp = await import("node:child_process"); cp.spawn("x"); }`: `run child_process.spawn`,
	})
	if got := envReconcileClass("dynamic", "setTimeout(...)", envClassRecorded); got != envClassRecorded {
		t.Errorf("envReconcileClass(setTimeout(...)) = %q, want recorded: Node runs no string", got)
	}
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.mjs"), `process.env.A; let exec = /x/; exec.exec("y"); function f(spawn) { spawn(1); } this._extensions = {}; ext.loadExtensions(); o.paths = [];`)
	if entries, err := ReadBundleEnv(bundle); err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return strings.HasPrefix(e.Key, "run ") }) {
		t.Errorf("ReadBundleEnv() with names that run nothing = %v, %v, want no run entry", entries, err)
	}
}

// A held use is placed at the name that the walk reaches, not at a member of
// the same name before it, so its fingerprint reads the code around the use.
func TestReadBundleEnvPlacesHeldUses(t *testing.T) {
	t.Parallel()

	fingerprint := func(member string) string {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\nimport {spawn as s} from \"node:child_process\";\no."+member+";\n"+strings.Repeat("w();\n", 64)+"s(\"x\");\n")
		entries, err := ReadBundleEnv(bundle)
		for _, e := range entries {
			if e.Key == "run child_process.spawn" {
				return e.Context
			}
		}
		t.Fatalf("ReadBundleEnv() = %v, %v, want run child_process.spawn", entries, err)
		return ""
	}
	if one, two := fingerprint("s"), fingerprint("q"); one != two {
		t.Errorf("the fingerprint of s(\"x\") changes with the member o.s before it: %q, %q", one, two)
	}
}

// A child that runs Node is held, and a fork or Worker whose execArgv is not
// the one it inherits, which carries the env guard; a debugger flag is
// refused as a flag that loads code is.
func TestReadBundleEnvHoldsNodeChildren(t *testing.T) {
	t.Parallel()

	envHeld(t, map[string]string{
		`spawn(process.execPath, args, {});`:                                    `run node child`,
		`execFile("node", ["-v"]);`:                                             `run node child`,
		`fork(__dirname + "/gemini.js", [], {execArgv: []});`:                   `run execArgv ...`,
		`new Worker(__dirname + "/w.js", {execArgv: ["--no-warnings"]});`:       `run execArgv ...`,
		`fork(__dirname + "/w.js", [], {execArgv: process.execArgv.slice(1)});`: `run execArgv process.execArgv.slice()`,
		`fork(__dirname + "/w.js", [], {execArgv: process.argv});`:              `run execArgv process.argv`,
		`fork(__dirname + "/w.js", [], {execArgv: other.execArgv});`:            `run execArgv other.execArgv`,
	})
	for _, src := range []string{`spawn("node", ["--inspect=9230", "-v"]);`, `spawn("git", ["--inspect-brk=0"]);`, `spawn(process.execPath, ["--inspect", "x"]);`, `fork(__dirname + "/w.js", [], {execArgv: ["--inspect-port=1"]});`} {
		bundle := t.TempDir()
		mustWriteText(t, filepath.Join(bundle, "a.mjs"), "process.env.A;\n"+src)
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "outside the bundle") {
			t.Errorf("ReadBundleEnv() with %s = %v, want a refusal", src, err)
		}
	}
}

// A write of process.env, by name, by key, as a whole, through an alias, a
// pattern, delete, ++ or a call that sets a key, is held apart from a read of
// the name; a variable that held it and now holds another is no write.
func TestReadBundleEnvHoldsEnvWrites(t *testing.T) {
	t.Parallel()

	envHeld(t, map[string]string{
		`process.env.PATH = "/x:" + process.env.PATH;`:           `write process.env.PATH`,
		`process.env["HOME"] ||= "/x";`:                          `write process.env.HOME`,
		`delete process.env.HOME;`:                               `write process.env.HOME`,
		`process.env.N++;`:                                       `write process.env.N`,
		`const e = process.env; e[k] = 1;`:                       `write process.env.[...]`,
		`({a: process.env.Q = 1} = o);`:                          `write process.env.Q`,
		`process.env = {...process.env, X: "1"};`:                `write process.env`,
		`Object.assign(process.env, {A: "1"});`:                  `write process.env by Object.assign`,
		`Object.defineProperty(process.env, "X", {value: "1"});`: `write process.env by Object.defineProperty`,
		`Reflect.deleteProperty(process.env, "X");`:              `write process.env by Reflect.deleteProperty`,
		`Object.setPrototypeOf(process.env, p);`:                 `write process.env by Object.setPrototypeOf`,
	})
	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.mjs"), `let e = process.env; e = {}; Object.assign({}, process.env); o.env = {}; x = process.env.A;`)
	if entries, err := ReadBundleEnv(bundle); err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return strings.HasPrefix(e.Key, "write ") }) {
		t.Errorf("ReadBundleEnv() with writes of copies = %v, %v, want no write entry", entries, err)
	}
}

// A bin, main, exports or imports key in another case, or a second bin, is
// refused: Go's struct decoding folds case and takes the last of two, while
// the wrapper's jq reads .bin exactly.
func TestCheckGeminiBinRefusesFoldedKeys(t *testing.T) {
	t.Parallel()

	for _, json := range []string{
		`{"bin": "README.md", "Bin": "bundle/gemini.js"}`, `{"BIN": "bundle/gemini.js"}`, `{"bin": "bundle/gemini.js", "Main": "x.js"}`,
		`{"bin": "bundle/gemini.js", "EXPORTS": {}}`, `{"bin": "bundle/gemini.js", "Imports": {}}`, `{"bin": "x.js", "bin": "bundle/gemini.js"}`,
		`{"bin": "bundle/gemini.js"} {}`, `["bin"]`,
	} {
		root := t.TempDir()
		mustWriteText(t, filepath.Join(root, "package.json"), json)
		if err := CheckGeminiBin(filepath.Join(root, "bundle")); err == nil {
			t.Errorf("CheckGeminiBin() with %s = nil, want an error", json)
		}
	}
	root := t.TempDir()
	mustWriteText(t, filepath.Join(root, "package.json"), `{"name": "@google/gemini-cli", "bin": {"gemini": "bundle/gemini.js"}, "binary": 1, "mainly": 2}`)
	if err := CheckGeminiBin(filepath.Join(root, "bundle")); err != nil {
		t.Errorf("CheckGeminiBin() with other keys = %v, want nil", err)
	}
}

// A copy of a use whose context copies a reviewed one, in its file or in a
// new file, changes the count and the fingerprint of its entry, while a file
// that repeats another whole, as the bundle repeats a chunk, does not.
func TestParseBundleEnvCountsEachCopy(t *testing.T) {
	t.Parallel()
	pad := strings.Repeat("w(); ", 16)
	first := pad + "process[k];\n" + pad
	second := "class B { m(k) { this.v = process[k] ?? 0; } }\n" + pad
	file := first + "\n" + second + "\n"
	entry := func(src string) EnvInventoryEntry {
		for _, entry := range ParseBundleEnv(src) {
			if entry.Key == "process[...]" {
				return entry
			}
		}
		t.Fatalf("ParseBundleEnv(%q) has no process[...] entry", src)
		return EnvInventoryEntry{}
	}
	base := entry(file)
	if got := entry(file + envFileSeparator + file); got != base {
		t.Errorf("ParseBundleEnv() with a repeated file = %v, want %v", got, base)
	}
	for name, src := range map[string]string{
		"a copy in the file":  file + first + "\n",
		"a copy in a new one": file + envFileSeparator + first + "\n",
	} {
		if got := entry(src); got.Count <= base.Count || got.Context == base.Context {
			t.Errorf("ParseBundleEnv() with %s = %v, want more than %v", name, got, base)
		}
	}
	// Two uses that read the same text around them still count twice.
	far := strings.Repeat("w(); ", envContextReach/5+1)
	if got := entry(far + "process[k];\n" + far + "process[k];\n" + far); got.Count != 2 {
		t.Errorf("ParseBundleEnv() with two uses in the same text = %v, want a count of 2", got)
	}
}
