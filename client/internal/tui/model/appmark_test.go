package model

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// boxSummary is the summary a box sends with st, by a copy of the box's
// own rule (summaryOf, liveswap/motel_routes.go), as it reads after the
// wire.
func boxSummary(t *testing.T, st wire.Status) *wire.AppSummary {
	t.Helper()
	sum := &wire.AppSummary{Phase: st.Phase, Running: st.Running, CurrentVersion: st.CurrentVersion}
	if st.Watchdog != nil {
		sum.Watchdog = st.Watchdog.State
	}
	if len(st.Deploys) > 0 {
		sum.NewestDeploy = &st.Deploys[0]
	}
	if st.Deploying != nil {
		sum.Deploying = st.Deploying.Version
	}
	b, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	var out wire.AppSummary
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

// fill sets v and every field within it: a text to "failed", a number to
// 9, a list or a map to one entry.
func fill(v reflect.Value) {
	switch v.Interface().(type) {
	case time.Time:
		v.Set(reflect.ValueOf(rowNow.Add(-3 * time.Minute)))
		return
	case json.RawMessage:
		v.SetBytes([]byte(`"failed"`))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Map:
		key, of := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key)
		fill(of)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, of)
	case reflect.String:
		v.SetString("failed")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Float64:
		v.SetFloat(9)
	case reflect.Uint64:
		v.SetUint(9)
	default:
		v.SetInt(9)
	}
}

// noSummaryHolds is st with every fact its summary does not hold set, by
// fill, to one that tells of a failure.
func noSummaryHolds(st wire.Status) wire.Status {
	var out wire.Status
	fill(reflect.ValueOf(&out).Elem())
	out.Phase, out.Running, out.CurrentVersion, out.Deploys = st.Phase, st.Running, st.CurrentVersion, st.Deploys
	out.Watchdog.State = ""
	if st.Watchdog != nil {
		out.Watchdog.State = st.Watchdog.State
	}
	if st.Deploying == nil {
		out.Deploying = nil
	} else {
		out.Deploying.Version = st.Deploying.Version
	}
	return out
}

// markStatuses is every status the marks can tell apart: a version or
// none × running or not × every phase, watchdog state and newest deploy
// × a deploy named in flight or none, each twice: with no fact its
// summary does not hold but an older deploy, and with every one
// (noSummaryHolds). The newest deploy is none, v1 that succeeded, or one
// that failed: v2, v4 before its first phase, or v5 at a time that does
// not read.
func markStatuses() []wire.Status {
	var out []wire.Status
	failedBefore := wire.DeploySummary{Version: "v0", Status: "failed"}
	ago := json.RawMessage(`"2026-11-15T14:09:40Z"`)
	newests := [][]wire.DeploySummary{
		nil,
		{{Version: "v1", Status: "succeeded"}, failedBefore},
		{{Version: "v2", Status: "failed", Phase: "soaking", FinishedAt: ago}, failedBefore},
		{{Version: "v4", Status: "failed", FinishedAt: ago}, failedBefore},
		{{Version: "v5", Status: "failed", Phase: "soaking", FinishedAt: json.RawMessage(`"[redacted:DAY]"`)}, failedBefore},
	}
	for _, version := range []string{"", "v1"} {
		for _, running := range []bool{false, true} {
			for _, phase := range []string{"idle", "downloading", "extracting", "preparing", "starting", "soaking", "promoting", "draining", "stopping_old"} {
				for _, wd := range []string{"", "disabled", "idle", "grace", "watching", "backoff", "throttled"} {
					for _, deploying := range []string{"", "v3"} {
						for _, newest := range newests {
							st := wire.Status{Phase: phase, Running: running, CurrentVersion: version, Deploys: newest}
							if wd != "" {
								st.Watchdog = &wire.Watchdog{State: wd}
							}
							if deploying != "" {
								st.Deploying = &wire.DeployInFlight{Version: deploying}
							}
							out = append(out, st, noSummaryHolds(st))
						}
					}
				}
			}
		}
	}
	return out
}

// asJSON is a summary as a failure's message says it.
func asJSON(t *testing.T, sum wire.AppSummary) string {
	t.Helper()
	b, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// markName names a status of markStatuses.
func markName(t *testing.T, st wire.Status) string {
	t.Helper()
	return fmt.Sprintf("%s, the facts no summary holds set: %v", asJSON(t, *boxSummary(t, st)), st.Unit != "")
}

// TestRowOfEveryStatus: over markStatuses, an app's row says the word,
// the mark and the reason of the first state here that holds. A state
// that is not the deploy's own says the deploy in flight before its
// reason.
func TestRowOfEveryStatus(t *testing.T) {
	t.Parallel()
	for _, st := range markStatuses() {
		watchdog, failures, restarts, cause := "", "0 failed checks", "0 restarts", ""
		if w := st.Watchdog; w != nil {
			watchdog = w.State
			if w.Failures == 9 {
				failures, restarts, cause = "9 failed checks", "9 restarts", `; last cause "failed"`
			}
		}
		deployed, failed := st.CurrentVersion != "", len(st.Deploys) > 0 && st.Deploys[0].Status == "failed"
		word, flight := "", ""
		if st.Deploying != nil {
			word, flight = "deploying", "deploying v3"
		}
		if st.Phase != "idle" {
			word, flight = st.Phase, "deploying"
			if st.Deploying != nil {
				flight += " v3"
			}
			flight += ": " + st.Phase
		}
		over := ""
		if word != "" {
			flight += " (seen 12s ago)"
			over = flight + "; "
		}
		how := ""
		if failed {
			how = map[string]string{"v2": "v2 failed in soaking 3m ago", "v4": "v4 failed 3m ago", "v5": "v5 failed in soaking"}[st.Deploys[0].Version]
		}
		serves := ""
		if deployed {
			serves = "; v1 serves"
		}
		state := map[bool]string{false: "not deployed", true: "running"}[deployed]
		for _, c := range []struct {
			holds bool
			word  string
			mark  Mark
			why   string
		}{
			{!deployed && word != "", word, MarkMoving, flight},
			{deployed && watchdog == "throttled", "throttled", MarkBroken, over + "throttled: " + restarts + " in its window" + cause},
			{deployed && !st.Running, "stopped", MarkBroken, over + "stopped: v1 is not running"},
			{deployed && watchdog == "backoff", "backoff", MarkLook, over + "backoff: the watchdog waits to restart it; " + failures + " in a row"},
			{word != "", word, MarkMoving, flight},
			{failed, state, MarkLook, "newest deploy " + how + serves},
			{!deployed, "not deployed", MarkNothing, ""},
			{true, "running", MarkNone, ""},
		} {
			if !c.holds {
				continue
			}
			s := &Session{Host: "deploy.example.com", Engine: NewEngine(rowNow), apps: map[string]*appData{"blog": heldRow(st, 12*time.Second, nil)}}
			r := s.row(wire.AppEntry{Name: "blog"}, rowNow)
			if got := r.Cells[ColState].String(); got != c.word || r.Mark != c.mark || r.Why.Text() != c.why {
				t.Errorf("%s:\n got %q %q %q\nwant %q %q %q", markName(t, st), got, r.Mark.Glyph(), r.Why.Text(), c.word, c.mark.Glyph(), c.why)
			}
			break
		}
	}
}

// TestStatusOfASummary: the status StatusOf makes of a summary has every
// field of the summary, whatever fields a summary has.
func TestStatusOfASummary(t *testing.T) {
	t.Parallel()
	var sum wire.AppSummary
	fill(reflect.ValueOf(&sum).Elem())
	if got := boxSummary(t, StatusOf(sum)); !reflect.DeepEqual(*got, sum) {
		t.Errorf("the summary of its status is\n%s, want\n%s", asJSON(t, *got), asJSON(t, sum))
	}
}

// TestAppMarkOnce: over markStatuses, an app's row, its status and the
// status's own summary give one mark; and with every status fresh, the
// list's count of the apps that need a look is the apps tab's, and its
// worst mark the first of the rows by attention, for each app alone and
// for all of them in one list.
func TestAppMarkOnce(t *testing.T) {
	t.Parallel()
	all := &Session{Host: "deploy.example.com", Engine: NewEngine(rowNow), apps: map[string]*appData{}, List: &Got[wire.Apps]{At: rowNow}}
	same := func(s *Session, at string) {
		t.Helper()
		v, l := s.AppsView(rowNow, "", 0, 0, nil), s.LookAt(rowNow)
		want := BoxLook{Look: LookKnown, Apps: v.Counts.All, Need: v.Counts.Need, Worst: min(v.Rows[0].Mark, MarkNone)}
		if l != want {
			t.Errorf("%s: the list says %+v, the apps tab %+v", at, l, want)
		}
	}
	for i, st := range markStatuses() {
		name, sum := fmt.Sprintf("app-%d", i), boxSummary(t, st)
		at := markName(t, st)
		entry := wire.AppEntry{Name: name, Summary: sum}
		all.List.V.Apps, all.apps[name] = append(all.List.V.Apps, entry), heldRow(st, 12*time.Second, nil)
		row := all.row(entry, rowNow).Mark
		_, ofStatus, _ := appOf(st)
		_, ofSummary, _ := appOf(StatusOf(*sum))
		if row != ofStatus || row != ofSummary {
			t.Errorf("%s: the row is %q, the status %q, the summary %q", at, row.Glyph(), ofStatus.Glyph(), ofSummary.Glyph())
		}
		same(&Session{Host: all.Host, Engine: NewEngine(rowNow), apps: map[string]*appData{name: all.apps[name]},
			List: &Got[wire.Apps]{V: wire.Apps{Apps: []wire.AppEntry{entry}}, At: rowNow}}, at)
	}
	same(all, "all of them")
}

// statusReads is what the function name of files, handed a status as its
// parameter i, reads of it, and so does every function of files it hands
// the status on to: each read named as one of st, and st alone where the
// status goes whole anywhere else.
func statusReads(t *testing.T, files []*ast.File, name string, i int) []string {
	t.Helper()
	fns := map[string]*ast.FuncDecl{}
	for _, f := range files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
				fns[fn.Name.Name] = fn
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	var walk func(name string, i int)
	walk = func(name string, i int) {
		if key := name + strconv.Itoa(i); seen[key] {
			return
		} else {
			seen[key] = true
		}
		var params []string
		for _, f := range fns[name].Type.Params.List {
			for _, n := range f.Names {
				params = append(params, n.Name)
			}
		}
		var up []ast.Node
		ast.Inspect(fns[name].Body, func(n ast.Node) bool {
			if n == nil {
				up = up[:len(up)-1]
				return true
			}
			up = append(up, n)
			if id, ok := n.(*ast.Ident); !ok || id.Name != params[i] {
				return true
			}
			read, at := "st", len(up)-1
			for ; at > 0; at-- {
				if sel, ok := up[at-1].(*ast.SelectorExpr); ok && sel.X == up[at] {
					read += "." + sel.Sel.Name
				} else if ix, ok := up[at-1].(*ast.IndexExpr); ok && ix.X == up[at] {
					read += "[" + types.ExprString(ix.Index) + "]"
				} else {
					break
				}
			}
			call, _ := up[at-1].(*ast.CallExpr)
			if call != nil && types.ExprString(call.Fun) == "len" {
				read, at = "len("+read+")", at-1
			} else if call != nil && read == "st" {
				fn, _ := call.Fun.(*ast.Ident)
				if arg := slices.Index(call.Args, up[at].(ast.Expr)); fn != nil && fns[fn.Name] != nil && arg >= 0 {
					walk(fn.Name, arg)
					return true
				}
			}
			if b, ok := up[at-1].(*ast.BinaryExpr); ok && b.X == up[at] && (strings.HasPrefix(read, "len(") || types.ExprString(b.Y) == "nil") {
				read += " " + b.Op.String() + " " + types.ExprString(b.Y)
			}
			// All of a deploy of the list is in a summary, when it is the
			// newest.
			if strings.HasPrefix(read, "st.Deploys[0].") {
				read = "st.Deploys[0]"
			}
			out = append(out, read)
			return true
		})
	}
	walk(name, i)
	slices.Sort(out)
	return slices.Compact(out)
}

// TestMarkReadsTheSummary: by the source, appOf and every function it
// hands the status to read these facts of it and no other. A summary
// holds each but whether there is a watchdog, which it gives as one with
// no state (TestAppMarkOnce has both). And a row's mark is appOf's of the
// app's one status, or its read state's; and that one status is the status
// held, or StatusOf the summary with these facts of the status and no other.
func TestMarkReadsTheSummary(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	var apps *ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
		if name == "apps.go" {
			apps = f
		}
	}
	want := []string{"len(st.Deploys) > 0", "st.CurrentVersion", "st.Deploying != nil", "st.Deploys[0]", "st.Phase", "st.Running", "st.Watchdog != nil", "st.Watchdog.State"}
	if got := statusReads(t, files, "appOf", 0); !slices.Equal(got, want) {
		t.Errorf("appOf reads\n%q of a status, want\n%q", got, want)
	}

	var marks []string
	inRow, inOne := false, false
	var one []string
	ast.Inspect(apps, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			inRow, inOne = n.Name.Name == "row", n.Name.Name == "one"
		case *ast.CallExpr:
			if types.ExprString(n.Fun) == "set" {
				marks = append(marks, "set "+types.ExprString(n.Args[0]))
			}
		case *ast.KeyValueExpr:
			if types.ExprString(n.Key) == "Mark" {
				marks = append(marks, "Mark: "+types.ExprString(n.Value))
			}
		case *ast.UnaryExpr:
			if x := types.ExprString(n.X); n.Op == token.AND && (x == "mark" || strings.HasSuffix(x, ".Mark")) {
				marks = append(marks, "&"+x)
			}
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				if x := types.ExprString(l); inOne && (x == "st" || strings.HasPrefix(x, "st.") || x == "of" || strings.HasPrefix(x, "of.")) {
					one = append(one, x+" = "+types.ExprString(n.Rhs[min(i, len(n.Rhs)-1)]))
				} else if x == "mark" || strings.HasSuffix(x, ".Mark") || inRow && (x == "st" || strings.HasPrefix(x, "st.")) {
					marks = append(marks, x+" = "+types.ExprString(n.Rhs[min(i, len(n.Rhs)-1)]))
				}
			}
		}
		return true
	})
	slices.Sort(marks)
	if got, want := marks, []string{"Mark: MarkNone", "mark = appOf(st)", "r.Mark = m", "set mark", "set mark", "set mark", "set tok.Mark", "st = s.one(e)"}; !slices.Equal(got, want) {
		t.Errorf("a row's mark is given by\n%q, want\n%q", got, want)
	}
	if want := []string{"st = s.apps[e.Name].st.V", "of = StatusOf(*e.Summary)", "of.Metrics = st.Metrics", "of.Caps = st.Caps", "of.Watchdog = w"}; !slices.Equal(one, want) {
		t.Errorf("an app's one status is given by\n%q, want\n%q", one, want)
	}

	for body, want := range map[string]string{
		`_ = st.Later`:                        "st.Later",
		`_ = st.Watchdog.Failures >= 10`:      "st.Watchdog.Failures",
		`_ = st.Deploys[1].Status`:            "st.Deploys[1].Status",
		`_ = len(st.Deploys) > 1`:             "len(st.Deploys) > 1",
		`for range st.Deploys {}`:             "st.Deploys",
		`w := *st.Watchdog; _ = w`:            "st.Watchdog",
		`_ = func() bool { return st.Later }`: "st.Later",
		`_ = helper(1, st)`:                   "st.Unit",
		`_ = other.Helper(st)`:                "st",
		`_ = st.Method()`:                     "st.Method",
		`x := st; _ = x.Unit`:                 "st",
		`_ = helper(1, &st)`:                  "st",
		`h := helper; _ = h(1, st)`:           "st",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "probe.go", "package model\nfunc probe(st T) { "+body+" }\nfunc helper(n int, of T) bool { return of.Unit != \"\" }", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := statusReads(t, []*ast.File{f}, "probe", 0); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: reads %q, want %q", body, got, want)
		}
	}
}

// TestAppNeedsALook: which apps the list counts, and by which mark, in
// the words of phase 2's spec, 2.3.
func TestAppNeedsALook(t *testing.T) {
	t.Parallel()
	failed := &wire.DeploySummary{Version: "v2", Status: "failed"}
	for _, c := range []struct {
		name string
		sum  wire.AppSummary
		mark Mark
	}{
		{"running", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: "watching"}, MarkNone},
		{"not deployed", wire.AppSummary{Phase: "idle"}, MarkNothing},
		{"stopped", wire.AppSummary{Phase: "idle", CurrentVersion: "v1", Watchdog: "watching"}, MarkBroken},
		{"throttled", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: "throttled"}, MarkBroken},
		{"in backoff", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: "backoff"}, MarkLook},
		{"stopped, in backoff", wire.AppSummary{Phase: "idle", CurrentVersion: "v1", Watchdog: "backoff"}, MarkBroken},
		{"the newest deploy failed", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", NewestDeploy: failed}, MarkLook},
		{"the first deploy failed", wire.AppSummary{Phase: "idle", NewestDeploy: failed}, MarkLook},
		{"a deploy on its way, by its phase", wire.AppSummary{Phase: "soaking", Running: true, CurrentVersion: "v1"}, MarkMoving},
		{"a deploy on its way, by its version", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Deploying: "v2"}, MarkMoving},
		{"the first deploy on its way", wire.AppSummary{Phase: "downloading", Deploying: "v1"}, MarkMoving},
		{"a deploy on its way over a failed one", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Deploying: "v3", NewestDeploy: failed}, MarkMoving},
		{"a deploy on its way, stopped", wire.AppSummary{Phase: "starting", CurrentVersion: "v1", Deploying: "v2"}, MarkBroken},
	} {
		if _, m, _ := appOf(StatusOf(c.sum)); m != c.mark {
			t.Errorf("%s: %q, want %q", c.name, m.Glyph(), c.mark.Glyph())
		}
	}
}
