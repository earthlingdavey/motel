package access

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestDecideTable writes Decide's table out cell by cell: every kind
// of principal, the zero one included, against every action, on the
// resource each action is taken on. A cell the test does not list
// fails it, so an action or a kind added to the table is added here.
func TestDecideTable(t *testing.T) {
	kinds := []struct {
		name string
		p    Principal
	}{
		{"none", Principal{}},
		{"deployer of blog", Principal{Kind: AppDeployer, App: "blog"}},
		{"box channel", Principal{Kind: BoxChannel}},
		{"viewer of blog", Principal{Kind: Person, Name: "bob", Views: &Views{Viewer: Scopes{Apps: []string{"blog"}}}}},
		{"viewer of the box", Principal{Kind: Person, Name: "carol", Views: &Views{Viewer: Scopes{Box: true}}}},
		{"logs of blog", Principal{Kind: Person, Name: "erin", Views: &Views{Logs: Scopes{Apps: []string{"blog"}}}}},
		{"logs of the box", Principal{Kind: Person, Name: "frank", Views: &Views{Logs: Scopes{Box: true}}}},
		{"person with no grant", Principal{Kind: Person, Name: "dave", Views: &Views{}}},
		{"health of the box", Principal{Kind: Person, Name: "hana", Views: &Views{Health: true}}},
		{"every grant on the box", Principal{Kind: Person, Name: "ivy", Views: &Views{Viewer: Scopes{Box: true}, Logs: Scopes{Box: true}, Health: true}}},
	}
	// The resource each action is taken on: the deployer's own app for
	// an app action, the box ("") for a box action.
	on := map[Action]string{
		AppStatus: "blog", AppDeployRecord: "blog", AppDeploy: "blog", AppRollback: "blog",
		BoxStatus: "", BoxPushResult: "", BoxPush: "", BoxWhoami: "", BoxApps: "", BoxBackups: "", BoxHealth: "",
		AppAlerts: "blog", BoxAlerts: "", AppRules: "blog", BoxRules: "", AppSeries: "blog", BoxSeries: "", AppLogs: "blog",
	}
	want := map[string]map[Action]bool{
		"none": {
			AppStatus: false, AppDeployRecord: false, AppDeploy: false, AppRollback: false,
			BoxStatus: false, BoxPushResult: false, BoxPush: false, BoxWhoami: false, BoxApps: false, BoxBackups: false, BoxHealth: false, AppAlerts: false, BoxAlerts: false,
			AppRules: false, BoxRules: false, AppSeries: false, BoxSeries: false, AppLogs: false,
		},
		"deployer of blog": {
			AppStatus: true, AppDeployRecord: true, AppDeploy: true, AppRollback: true,
			BoxStatus: false, BoxPushResult: false, BoxPush: false, BoxWhoami: false, BoxApps: false, BoxBackups: false, BoxHealth: false, AppAlerts: false, BoxAlerts: false,
			AppRules: false, BoxRules: false, AppSeries: false, BoxSeries: false, AppLogs: false,
		},
		"box channel": {
			AppStatus: false, AppDeployRecord: false, AppDeploy: false, AppRollback: false,
			BoxStatus: true, BoxPushResult: true, BoxPush: true, BoxWhoami: false, BoxApps: false, BoxBackups: false, BoxHealth: false, AppAlerts: false, BoxAlerts: false,
			AppRules: false, BoxRules: false, AppSeries: false, BoxSeries: false, AppLogs: false,
		},
		"viewer of blog": {
			AppStatus: true, AppDeployRecord: true, AppDeploy: false, AppRollback: false,
			BoxStatus: false, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: false, BoxHealth: false, AppAlerts: true, BoxAlerts: false,
			AppRules: true, BoxRules: false, AppSeries: true, BoxSeries: false, AppLogs: false,
		},
		"viewer of the box": {
			AppStatus: true, AppDeployRecord: true, AppDeploy: false, AppRollback: false,
			BoxStatus: true, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: true, BoxHealth: false, AppAlerts: true, BoxAlerts: true,
			AppRules: true, BoxRules: true, AppSeries: true, BoxSeries: true, AppLogs: false,
		},
		// A logs grant gives what viewer gives on the same scope, and the
		// app's logs; no viewer grant gives logs.
		"logs of blog": {
			AppStatus: true, AppDeployRecord: true, AppDeploy: false, AppRollback: false,
			BoxStatus: false, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: false, BoxHealth: false, AppAlerts: true, BoxAlerts: false,
			AppRules: true, BoxRules: false, AppSeries: true, BoxSeries: false, AppLogs: true,
		},
		"logs of the box": {
			AppStatus: true, AppDeployRecord: true, AppDeploy: false, AppRollback: false,
			BoxStatus: true, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: true, BoxHealth: false, AppAlerts: true, BoxAlerts: true,
			AppRules: true, BoxRules: true, AppSeries: true, BoxSeries: true, AppLogs: true,
		},
		// A health grant gives the box's health and nothing else, and no
		// other grant gives it.
		"health of the box": {
			AppStatus: false, AppDeployRecord: false, AppDeploy: false, AppRollback: false,
			BoxStatus: false, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: false, BoxHealth: true, AppAlerts: false, BoxAlerts: false,
			AppRules: false, BoxRules: false, AppSeries: false, BoxSeries: false, AppLogs: false,
		},
		"every grant on the box": {
			AppStatus: true, AppDeployRecord: true, AppDeploy: false, AppRollback: false,
			BoxStatus: true, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: true, BoxHealth: true, AppAlerts: true, BoxAlerts: true,
			AppRules: true, BoxRules: true, AppSeries: true, BoxSeries: true, AppLogs: true,
		},
		"person with no grant": {
			AppStatus: false, AppDeployRecord: false, AppDeploy: false, AppRollback: false,
			BoxStatus: false, BoxPushResult: false, BoxPush: false, BoxWhoami: true, BoxApps: true, BoxBackups: false, BoxHealth: false, AppAlerts: false, BoxAlerts: false,
			AppRules: false, BoxRules: false, AppSeries: false, BoxSeries: false, AppLogs: false,
		},
	}
	for _, k := range kinds {
		for _, a := range Actions() {
			allowed, listed := want[k.name][a]
			if !listed {
				t.Errorf("%s, %s: no cell in the test", k.name, a)
				continue
			}
			if err := Decide(k.p, a, on[a]); (err == nil) != allowed {
				t.Errorf("Decide(%s, %s, %q) = %v, want allowed %v", k.name, a, on[a], err, allowed)
			}
		}
	}
	for name, cells := range want {
		for a := range cells {
			if !slices.Contains(Actions(), a) {
				t.Errorf("%s, %s: the test has a cell for an action the table does not know", name, a)
			}
		}
	}
}

// TestAllowedCells pins the table itself, both ways: every allowed
// (kind, action) pair is written out here, and the package's table
// holds exactly these. TestDecideTable asks each action on its own
// resource, where the scope check refuses an app kind on a box action
// (and the reverse) before the table is read; this sees such a cell.
func TestAllowedCells(t *testing.T) {
	want := []cell{
		{AppDeployer, AppStatus},
		{AppDeployer, AppDeployRecord},
		{AppDeployer, AppDeploy},
		{AppDeployer, AppRollback},
		{BoxChannel, BoxStatus},
		{BoxChannel, BoxPushResult},
		{BoxChannel, BoxPush},
		{Person, AppStatus},
		{Person, AppDeployRecord},
		{Person, BoxStatus},
		{Person, BoxWhoami},
		{Person, BoxApps},
		{Person, BoxBackups},
		{Person, BoxHealth},
		{Person, AppAlerts},
		{Person, BoxAlerts},
		{Person, AppRules},
		{Person, BoxRules},
		{Person, AppSeries},
		{Person, BoxSeries},
		{Person, AppLogs},
	}
	for _, c := range allowed {
		if !slices.Contains(want, c) {
			t.Errorf("the table allows kind %d to take %s; the test does not", c.kind, c.action)
		}
	}
	for _, c := range want {
		if !slices.Contains(allowed, c) {
			t.Errorf("the table does not allow kind %d to take %s; the test does", c.kind, c.action)
		}
	}
	if len(allowed) != len(want) {
		t.Errorf("the table has %d cells, want %d: one is listed twice", len(allowed), len(want))
	}
}

// TestDecideScope: a deployer is allowed on its own app only, and the
// box channel on the box only, whatever the action; an action the
// table does not know is refused to every kind.
func TestDecideScope(t *testing.T) {
	blog := Principal{Kind: AppDeployer, App: "blog"}
	for _, c := range []struct {
		name     string
		p        Principal
		a        Action
		resource string
	}{
		{"a deployer on another app", blog, AppDeploy, "shop"},
		{"a deployer on the box", blog, AppStatus, ""},
		{"a deployer of no app on the box", Principal{Kind: AppDeployer}, AppStatus, ""},
		{"the box channel on an app", Principal{Kind: BoxChannel}, BoxStatus, "blog"},
		{"an unknown action", blog, "app.made_up", "blog"},
		{"no action", Principal{Kind: BoxChannel}, "", ""},
		{"an unknown kind", Principal{Kind: BoxChannel + 1}, BoxStatus, ""},
	} {
		if err := Decide(c.p, c.a, c.resource); err == nil {
			t.Errorf("%s: allowed, want refused", c.name)
		}
	}
}

// TestActionsAreAppOrBox: every action is an app's or the box's, so
// the two webhooks' route tables between them can hold every action
// (liveswap's TestEveryActionHasARoute holds app.*, box's box.*).
func TestActionsAreAppOrBox(t *testing.T) {
	if len(Actions()) == 0 {
		t.Fatal("no actions")
	}
	for _, a := range Actions() {
		if !strings.HasPrefix(string(a), "app.") && !strings.HasPrefix(string(a), "box.") {
			t.Errorf("%s is neither an app action nor a box action", a)
		}
	}
}

// TestDecidePersonRefusals: what a person is told when Decide refuses,
// cell by cell: the role and scope that would take it, the same for
// every app a person's grants do not cover; a deploy source on a route
// of /_motel/ is told it needs a declared key; and nothing a person
// sends is taken on the wrong kind of resource.
func TestDecidePersonRefusals(t *testing.T) {
	bob := Principal{Kind: Person, Name: "bob", Views: &Views{Viewer: Scopes{Apps: []string{"blog"}}}}
	erin := Principal{Kind: Person, Name: "erin", Views: &Views{Logs: Scopes{Apps: []string{"blog"}}}}
	carol := Principal{Kind: Person, Name: "carol", Views: &Views{Viewer: Scopes{Box: true}}}
	frank := Principal{Kind: Person, Name: "frank", Views: &Views{Logs: Scopes{Box: true}}}
	for _, c := range []struct {
		name     string
		p        Principal
		a        Action
		resource string
		want     *Forbidden // nil: refused with no body to name
	}{
		{"another app", bob, AppStatus, "shop", &Forbidden{"viewer", "app"}},
		{"an app that does not exist", bob, AppDeployRecord, "ghost", &Forbidden{"viewer", "app"}},
		{"the box's status", bob, BoxStatus, "", &Forbidden{"viewer", "box"}},
		{"a push's result", bob, BoxPushResult, "", &Forbidden{"deployer", "box"}},
		{"a push", bob, BoxPush, "", &Forbidden{"deployer", "box"}},
		{"a deploy of a viewed app", bob, AppDeploy, "blog", &Forbidden{"deployer", "app"}},
		{"a rollback of a viewed app", bob, AppRollback, "blog", &Forbidden{"deployer", "app"}},
		{"no views", Principal{Kind: Person, Name: "dave"}, AppStatus, "blog", &Forbidden{"viewer", "app"}},
		{"a deployer asks who it is", Principal{Kind: AppDeployer}, BoxWhoami, "", &Forbidden{"key", "box"}},
		{"the box channel lists apps", Principal{Kind: BoxChannel}, BoxApps, "", &Forbidden{"key", "box"}},
		{"another app's alerts", bob, AppAlerts, "shop", &Forbidden{"viewer", "app"}},
		{"alerts of an app that does not exist", bob, AppAlerts, "ghost", &Forbidden{"viewer", "app"}},
		{"alerts with no views", Principal{Kind: Person, Name: "dave"}, AppAlerts, "blog", &Forbidden{"viewer", "app"}},
		{"a global deployer reads an app's alerts", Principal{Kind: AppDeployer}, AppAlerts, "blog", &Forbidden{"key", "app"}},
		{"a deployer reads its own app's alerts", Principal{Kind: AppDeployer, App: "blog"}, AppAlerts, "blog", &Forbidden{"key", "app"}},
		{"the box channel reads an app's alerts", Principal{Kind: BoxChannel}, AppAlerts, "blog", &Forbidden{"key", "app"}},
		{"an app's alerts on the box", bob, AppAlerts, "", nil},
		{"another app's series", bob, AppSeries, "shop", &Forbidden{"viewer", "app"}},
		{"the series of an app that does not exist", bob, AppSeries, "ghost", &Forbidden{"viewer", "app"}},
		{"series with no views", Principal{Kind: Person, Name: "dave"}, AppSeries, "blog", &Forbidden{"viewer", "app"}},
		{"a global deployer reads an app's series", Principal{Kind: AppDeployer}, AppSeries, "blog", &Forbidden{"key", "app"}},
		{"a deployer reads its own app's series", Principal{Kind: AppDeployer, App: "blog"}, AppSeries, "blog", &Forbidden{"key", "app"}},
		{"the box channel reads an app's series", Principal{Kind: BoxChannel}, AppSeries, "blog", &Forbidden{"key", "app"}},
		{"an app's series on the box", bob, AppSeries, "", nil},
		{"the box's alerts", bob, BoxAlerts, "", &Forbidden{"viewer", "box"}},
		{"the box's alerts with no views", Principal{Kind: Person, Name: "dave"}, BoxAlerts, "", &Forbidden{"viewer", "box"}},
		{"a deployer reads the box's alerts", Principal{Kind: AppDeployer}, BoxAlerts, "", &Forbidden{"key", "box"}},
		{"the box channel reads the box's alerts", Principal{Kind: BoxChannel}, BoxAlerts, "", &Forbidden{"key", "box"}},
		{"another app's rules", bob, AppRules, "shop", &Forbidden{"viewer", "app"}},
		{"rules of an app that does not exist", bob, AppRules, "ghost", &Forbidden{"viewer", "app"}},
		{"rules with no views", Principal{Kind: Person, Name: "dave"}, AppRules, "blog", &Forbidden{"viewer", "app"}},
		{"a deployer reads its own app's rules", Principal{Kind: AppDeployer, App: "blog"}, AppRules, "blog", &Forbidden{"key", "app"}},
		{"the box channel reads an app's rules", Principal{Kind: BoxChannel}, AppRules, "blog", &Forbidden{"key", "app"}},
		{"an app's rules on the box", bob, AppRules, "", nil},
		{"the box's rules", bob, BoxRules, "", &Forbidden{"viewer", "box"}},
		{"the box's rules with no views", Principal{Kind: Person, Name: "dave"}, BoxRules, "", &Forbidden{"viewer", "box"}},
		{"a deployer reads the box's rules", Principal{Kind: AppDeployer}, BoxRules, "", &Forbidden{"key", "box"}},
		{"the box channel reads the box's rules", Principal{Kind: BoxChannel}, BoxRules, "", &Forbidden{"key", "box"}},
		{"the box's series", bob, BoxSeries, "", &Forbidden{"viewer", "box"}},
		{"the box's series with no views", Principal{Kind: Person, Name: "dave"}, BoxSeries, "", &Forbidden{"viewer", "box"}},
		{"a logs reader of an app reads the box's series", erin, BoxSeries, "", &Forbidden{"viewer", "box"}},
		{"a global deployer reads the box's series", Principal{Kind: AppDeployer}, BoxSeries, "", &Forbidden{"key", "box"}},
		{"a deployer reads the box's series", Principal{Kind: AppDeployer, App: "blog"}, BoxSeries, "", &Forbidden{"key", "box"}},
		{"the box channel reads the box's series", Principal{Kind: BoxChannel}, BoxSeries, "", &Forbidden{"key", "box"}},
		{"the box's series of an app", carol, BoxSeries, "blog", nil},
		{"an app action on the box", bob, AppStatus, "", nil},
		{"a box action on an app", bob, BoxWhoami, "blog", nil},
		{"a logs reader of an app reads another app", erin, AppStatus, "shop", &Forbidden{"viewer", "app"}},
		{"a logs reader of an app reads the box's status", erin, BoxStatus, "", &Forbidden{"viewer", "box"}},
		{"a logs reader of an app reads the box's backups", erin, BoxBackups, "", &Forbidden{"viewer", "box"}},
		{"a viewer of the box reads its health", carol, BoxHealth, "", &Forbidden{"health", "box"}},
		{"a logs reader of the box reads its health", frank, BoxHealth, "", &Forbidden{"health", "box"}},
		{"a viewer of an app reads the box's health", bob, BoxHealth, "", &Forbidden{"health", "box"}},
		{"health with no grant", Principal{Kind: Person, Name: "dave", Views: &Views{}}, BoxHealth, "", &Forbidden{"health", "box"}},
		{"health with no views", Principal{Kind: Person, Name: "dave"}, BoxHealth, "", &Forbidden{"health", "box"}},
		{"a global deployer reads the box's health", Principal{Kind: AppDeployer}, BoxHealth, "", &Forbidden{"key", "box"}},
		{"a deployer reads the box's health", Principal{Kind: AppDeployer, App: "blog"}, BoxHealth, "", &Forbidden{"key", "box"}},
		{"the box channel reads the box's health", Principal{Kind: BoxChannel}, BoxHealth, "", &Forbidden{"key", "box"}},
		{"the box's health of an app", Principal{Kind: Person, Name: "hana", Views: &Views{Health: true}}, BoxHealth, "blog", nil},
		{"a health reader reads the box's status", Principal{Kind: Person, Name: "hana", Views: &Views{Health: true}}, BoxStatus, "", &Forbidden{"viewer", "box"}},
		{"a health reader reads an app's logs", Principal{Kind: Person, Name: "hana", Views: &Views{Health: true}}, AppLogs, "blog", &Forbidden{"logs", "app"}},
		{"a logs reader of an app deploys it", erin, AppDeploy, "blog", &Forbidden{"deployer", "app"}},
		{"a viewer of the app reads its logs", bob, AppLogs, "blog", &Forbidden{"logs", "app"}},
		{"a viewer of the box reads an app's logs", carol, AppLogs, "blog", &Forbidden{"logs", "app"}},
		{"a viewer of the box reads the logs of an app that does not exist", carol, AppLogs, "ghost", &Forbidden{"logs", "app"}},
		{"a logs reader of an app reads another app's logs", erin, AppLogs, "shop", &Forbidden{"logs", "app"}},
		{"a logs reader of an app reads the logs of an app that does not exist", erin, AppLogs, "ghost", &Forbidden{"logs", "app"}},
		{"logs with no grant", Principal{Kind: Person, Name: "dave", Views: &Views{}}, AppLogs, "blog", &Forbidden{"logs", "app"}},
		{"logs with no views", Principal{Kind: Person, Name: "dave"}, AppLogs, "blog", &Forbidden{"logs", "app"}},
		{"logs from a viewer of the app and the box", Principal{Kind: Person, Name: "gus", Views: &Views{Viewer: Scopes{Box: true, Apps: []string{"blog"}}}}, AppLogs, "blog", &Forbidden{"logs", "app"}},
		{"a global deployer reads an app's logs", Principal{Kind: AppDeployer}, AppLogs, "blog", &Forbidden{"key", "app"}},
		{"a deployer reads its own app's logs", Principal{Kind: AppDeployer, App: "blog"}, AppLogs, "blog", &Forbidden{"key", "app"}},
		{"the box channel reads an app's logs", Principal{Kind: BoxChannel}, AppLogs, "blog", &Forbidden{"key", "app"}},
		{"an app's logs on the box", frank, AppLogs, "", nil},
		{"no name", Principal{Kind: Person, Views: &Views{Viewer: Scopes{Box: true}}}, BoxStatus, "", nil},
		{"an unknown action", bob, "app.made_up", "blog", nil},
		{"a kind past the table", Principal{Kind: Person + 1}, BoxWhoami, "", nil},
	} {
		err := Decide(c.p, c.a, c.resource)
		var f *Forbidden
		switch {
		case err == nil:
			t.Errorf("%s: allowed", c.name)
		case c.want == nil && errors.As(err, &f):
			t.Errorf("%s: %v names what it needs", c.name, err)
		case c.want != nil && (!errors.As(err, &f) || *f != *c.want):
			t.Errorf("%s: %v, want %+v", c.name, err, *c.want)
		}
	}
	for _, f := range []Forbidden{{"viewer", "app"}, {"viewer", "box"}, {"logs", "app"}, {"health", "box"}, {"deployer", "app"}, {"deployer", "box"}, {"key", "box"}, {"key", "app"}} {
		if msg := f.Error(); strings.Contains(msg, "person") || strings.Contains(msg, "motel") {
			t.Errorf("%+v says %q", f, msg)
		}
	}
}

// TestEveryPersonCellHasACase: decidePerson refuses a person's cell
// that has no case of its own, to every person, a viewer and a logs
// reader of the box included; before, such a cell was allowed to every
// person, one with no grant among them.
func TestEveryPersonCellHasACase(t *testing.T) {
	const madeUp Action = "app.made_up"
	saved := allowed
	allowed = append(slices.Clone(allowed), cell{Person, madeUp})
	t.Cleanup(func() { allowed = saved })
	for _, p := range []Principal{
		{Kind: Person, Name: "carol", Views: &Views{Viewer: Scopes{Box: true}, Logs: Scopes{Box: true}}},
		{Kind: Person, Name: "bob", Views: &Views{Viewer: Scopes{Apps: []string{"blog"}}, Logs: Scopes{Apps: []string{"blog"}}}},
		{Kind: Person, Name: "dave", Views: &Views{}},
		{Kind: Person, Name: "erin"},
	} {
		var f *Forbidden
		if err := Decide(p, madeUp, "blog"); err == nil || errors.As(err, &f) {
			t.Errorf("%s: %v, want refused with no body to name", p.Name, err)
		}
	}
}

// TestAppLogsAllowed: the logs of an app are read with a logs grant on
// that app or on the box, whatever else the person holds, an app that
// is not here included for a logs reader of the box (the route's lookup
// answers it 404).
func TestAppLogsAllowed(t *testing.T) {
	for _, c := range []struct {
		name string
		v    Views
		app  string
	}{
		{"a logs reader of the app", Views{Logs: Scopes{Apps: []string{"blog"}}}, "blog"},
		{"a logs reader of the app and a viewer of it", Views{Viewer: Scopes{Apps: []string{"blog"}}, Logs: Scopes{Apps: []string{"blog"}}}, "blog"},
		{"a logs reader of two apps", Views{Logs: Scopes{Apps: []string{"blog", "shop"}}}, "shop"},
		{"a logs reader of the box", Views{Logs: Scopes{Box: true}}, "blog"},
		{"a logs reader of the box, a name that is no app", Views{Logs: Scopes{Box: true}}, "ghost"},
		{"a viewer of the box and a logs reader of the app", Views{Viewer: Scopes{Box: true}, Logs: Scopes{Apps: []string{"blog"}}}, "blog"},
	} {
		v := c.v
		if err := Decide(Principal{Kind: Person, Name: "bob", Views: &v}, AppLogs, c.app); err != nil {
			t.Errorf("%s, the logs of %s: %v", c.name, c.app, err)
		}
	}
	if got := (&Forbidden{"logs", "app"}).Error(); got != "this needs the logs role on this app" {
		t.Errorf("the 403's sentence: %q", got)
	}
	if got := (&Forbidden{"health", "box"}).Error(); got != "this needs the health role on the box" {
		t.Errorf("the health 403's sentence: %q", got)
	}
}
