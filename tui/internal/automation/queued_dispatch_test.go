package automation

import (
	"reflect"
	"strings"
	"testing"
)

// callbackScripts runs a test callback for each request so a fixture can
// simulate a long earlier action whose completion races an external edit.
type callbackScripts struct {
	calls []ScriptRequest
	run   func(ScriptRequest) ScriptResult
}

func (c *callbackScripts) Run(request ScriptRequest) ScriptResult {
	c.calls = append(c.calls, request)
	if c.run != nil {
		return c.run(request)
	}
	return ScriptResult{}
}

func queuedRule(id string, order int, script string) Rule {
	return Rule{
		ID: id, Name: id, ColumnID: "workflow:work", Event: EventAdded,
		Enabled: true, Order: order, Action: Action{Kind: ActionScript, Script: script},
		Completion: CompletionManual,
	}
}

func queuedT3Rule(id string, order int) Rule {
	return Rule{
		ID: id, Name: id, ColumnID: "workflow:work", Event: EventAdded,
		Enabled: true, Order: order, Action: Action{Kind: ActionT3},
		Completion: CompletionT3Tracked,
	}
}

func scriptPaths(calls []ScriptRequest) []string {
	paths := make([]string, len(calls))
	for index, call := range calls {
		paths[index] = call.ScriptPath
	}
	return paths
}

func TestDispatchRechecksBeforeEachQueuedActionAndSkipsChangedScript(t *testing.T) {
	rules := RuleSet{Version: 1, Rules: []Rule{
		queuedRule("first", 0, "/scripts/first.sh"),
		queuedRule("second", 1, "/scripts/second.sh"),
		queuedT3Rule("launch", 2),
	}}
	edited := false
	scripts := &callbackScripts{run: func(request ScriptRequest) ScriptResult {
		if request.ScriptPath == "/scripts/first.sh" {
			// The first action blocks while the user edits the later script.
			edited = true
		}
		return ScriptResult{}
	}}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	rechecks := 0
	result := Dispatch(DispatchRequest{
		Event: defaultEvent(), Rules: rules, ScriptExecutor: scripts, T3Launcher: t3,
		Recheck: func() []PendingChange {
			rechecks++
			if !edited {
				return nil
			}
			return []PendingChange{{
				Kind: ChangeScript, Path: "/scripts/second.sh", Revision: "rev-2",
				AffectedRuleIDs: []string{"second"}, Valid: true,
				Message: "second.sh changed outside Crow. Acknowledge it before affected automations launch.",
			}}
		},
	})

	if got := scriptPaths(scripts.calls); !reflect.DeepEqual(got, []string{"/scripts/first.sh"}) {
		t.Fatalf("script calls = %v, want only the first script", got)
	}
	if rechecks != 3 {
		t.Fatalf("rechecks = %d, want one immediately before each matched action", rechecks)
	}
	if got := runRuleIDs(result.Runs); !reflect.DeepEqual(got, []string{"first", "second", "launch"}) {
		t.Fatalf("run order = %v", got)
	}
	if result.Runs[0].State != RunStarted {
		t.Fatalf("in-flight first run = %+v, want it preserved as started", result.Runs[0])
	}
	if result.Runs[1].State != RunSkipped || !strings.Contains(result.Runs[1].Message, "changed outside Crow") {
		t.Fatalf("queued second run = %+v, want skipped with the exact change reason", result.Runs[1])
	}
	if result.Runs[2].State != RunStarted || len(t3.handoffs) != 1 {
		t.Fatalf("unrelated later rule = %+v launches = %d", result.Runs[2], len(t3.handoffs))
	}
	if len(result.PendingChanges) != 1 || result.PendingChanges[0].Kind != ChangeScript {
		t.Fatalf("pending changes = %+v, want the freshly detected script edit", result.PendingChanges)
	}
}

func TestRuleEditPausesQueuedT3ActionWithoutStoppingInFlightScript(t *testing.T) {
	rules := RuleSet{Version: 1, Rules: []Rule{
		queuedRule("first", 0, "/scripts/first.sh"),
		queuedT3Rule("launch", 1),
	}}
	edited := false
	scripts := &callbackScripts{run: func(ScriptRequest) ScriptResult {
		edited = true
		return ScriptResult{}
	}}
	t3 := &recordingT3{result: StartedLaunch(ThreadRef{ThreadID: "thread-1"})}
	result := Dispatch(DispatchRequest{
		Event: defaultEvent(), Rules: rules, ScriptExecutor: scripts, T3Launcher: t3,
		Recheck: func() []PendingChange {
			if !edited {
				return nil
			}
			// A rules-file edit may omit affected ids; every queued action that
			// has not started must still pause until acknowledgment.
			return []PendingChange{{
				Kind: ChangeRules, Valid: true,
				Message: "Automation rules changed outside Crow. Acknowledge the exact revision to activate it.",
			}}
		},
	})

	if len(scripts.calls) != 1 || result.Runs[0].State != RunStarted {
		t.Fatalf("in-flight script = %+v calls = %d", result.Runs, len(scripts.calls))
	}
	if len(t3.handoffs) != 0 {
		t.Fatal("a queued T3 rule launched after an unacknowledged rules edit")
	}
	if len(result.Runs) != 2 || result.Runs[1].State != RunSkipped {
		t.Fatalf("runs = %+v, want the queued T3 rule skipped", result.Runs)
	}
	if !strings.Contains(result.Runs[1].Message, "Skipped") {
		t.Fatalf("skipped message = %q", result.Runs[1].Message)
	}
}
