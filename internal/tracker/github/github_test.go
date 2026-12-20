package github

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ynny-github/toban/internal/tracker"
)

// fakeGh は `gh api graphql` の呼び出しごとに testdata の JSON を順に返し、引数を記録する。
type fakeGh struct {
	t         *testing.T
	responses []string
	calls     [][]string
}

func (f *fakeGh) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if len(f.responses) == 0 {
		f.t.Fatalf("unexpected gh call: %q", args)
	}
	name := f.responses[0]
	f.responses = f.responses[1:]
	return os.ReadFile("testdata/" + name)
}

var project3 = Config{
	Project:    "https://github.com/users/ynny-github/projects/3",
	StateField: "Status",
	Ready:      Names{"Todo"},
	Working:    Names{"In Progress"},
	Label:      "ready-for-agent",
	Assignee:   "ynny-github",
}

func numbers(issues []tracker.Issue) []int {
	var ns []int
	for _, i := range issues {
		ns = append(ns, i.Number)
	}
	return ns
}

func TestPollFindsCandidatesAndCountsWorking(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items.json"}}
	tr, err := New(project3, f.run)
	if err != nil {
		t.Fatal(err)
	}

	got, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// #2 は In Progress、#6〜#8 はラベルが違う
	if want := []int{3, 4, 5}; !slices.Equal(numbers(got.Candidates), want) {
		t.Errorf("candidates = %v, want %v", numbers(got.Candidates), want)
	}
	if got.Working != 1 || !slices.Equal(numbers(got.WorkingIssues), []int{2}) {
		t.Errorf("working = %d %v, want 1 [2]", got.Working, numbers(got.WorkingIssues))
	}
	c := got.Candidates[0]
	if c.ID != "PVTI_lAHOAouHos4BopILzhDZQyc" || c.Repo != "ynny-github/toban" || c.State != "Todo" ||
		c.URL != "https://github.com/ynny-github/toban/issues/3" {
		t.Errorf("candidate #3 = %+v", c)
	}
	args := strings.Join(f.calls[0], " ")
	for _, want := range []string{"owner: user(login: $login)", "login=ynny-github", "number=3", "field=Status"} {
		if !strings.Contains(args, want) {
			t.Errorf("gh args lack %q: %s", want, args)
		}
	}
}

// items-variants.json では #3 が closed、#4 に assignee がおらず、#5 が example/other のもの。
func TestPollSkipsClosedUnassignedAndOtherRepoIssues(t *testing.T) {
	cfg := project3
	cfg.Repos = []string{"ynny-github/toban"}
	f := &fakeGh{t: t, responses: []string{"items-variants.json"}}
	tr, _ := New(cfg, f.run)

	got, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 0 {
		t.Errorf("candidates = %v, want none", numbers(got.Candidates))
	}
}

// 同じ Issue を Working State に置いても、継続の対象にはならないが、同時実行数には数える。
func TestPollLeavesClosedUnassignedAndOtherRepoIssuesOutOfWorkingIssues(t *testing.T) {
	cfg := project3
	cfg.Repos = []string{"ynny-github/toban"}
	cfg.Ready, cfg.Working = Names{"In Progress"}, Names{"Todo"}
	f := &fakeGh{t: t, responses: []string{"items-variants.json"}}
	tr, _ := New(cfg, f.run)

	got, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.WorkingIssues) != 0 || got.Working != 5 { // #4〜#8（#3 は closed）
		t.Errorf("working = %d %v, want 5 and none to continue", got.Working, numbers(got.WorkingIssues))
	}
}

// closed の Issue は、ラベルや assignee によらず、対象リポジトリのものを closedAt つきで返す。
func TestPollReturnsClosedIssuesWithClosedAt(t *testing.T) {
	cfg := project3
	cfg.Repos = []string{"ynny-github/toban"}
	f := &fakeGh{t: t, responses: []string{"items-variants.json"}}
	tr, _ := New(cfg, f.run)

	got, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	if len(got.Closed) != 1 || got.Closed[0].Number != 3 || !got.Closed[0].ClosedAt.Equal(want) {
		t.Errorf("closed = %+v, want #3 closed at %v", got.Closed, want)
	}
}

func TestPollReadsEveryPage(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items-page1.json", "items-page2.json"}}
	tr, _ := New(project3, f.run)

	got, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{3, 4, 5}; !slices.Equal(numbers(got.Candidates), want) {
		t.Errorf("candidates = %v, want %v", numbers(got.Candidates), want)
	}
	if len(f.calls) != 2 || !slices.Contains(f.calls[1], "cursor=CURSOR1") {
		t.Errorf("second page was not requested with the cursor: %q", f.calls)
	}
}

func TestPollReportsGraphQLError(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items-noproject.json"}}
	tr, _ := New(project3, f.run)

	_, err := tr.Poll(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Could not resolve to a ProjectV2") {
		t.Errorf("got error %v, want the GraphQL message", err)
	}
}

func TestMoveToWorkingAndRestoreSetTheStateOption(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items.json", "set-state.json", "set-state.json"}}
	tr, _ := New(project3, f.run)
	poll, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	issue := poll.Candidates[0] // #3, Todo

	if err := tr.MoveToWorking(context.Background(), issue); err != nil {
		t.Fatal(err)
	}
	if err := tr.Restore(context.Background(), issue); err != nil {
		t.Fatal(err)
	}

	for i, option := range []string{"47fc9ee4", "f75ad846"} { // In Progress、Todo
		args := f.calls[i+1]
		for _, want := range []string{
			"project=PVT_kwHOAouHos4BopIL",
			"item=PVTI_lAHOAouHos4BopILzhDZQyc",
			"field=PVTSSF_lAHOAouHos4BopILzhnIQbU",
			"option=" + option,
		} {
			if !slices.Contains(args, want) {
				t.Errorf("call %d lacks %s: %q", i+1, want, args)
			}
		}
	}
}

func TestMoveToWorkingReportsGraphQLError(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items.json", "set-state-error.json"}}
	tr, _ := New(project3, f.run)
	poll, _ := tr.Poll(context.Background())

	err := tr.MoveToWorking(context.Background(), poll.Candidates[0])
	if err == nil || !strings.Contains(err.Error(), "does not belong to the field") {
		t.Errorf("got error %v, want the GraphQL message", err)
	}
}

// 設定した State 名が Project にないと、Issue が黙って Other に落ちるのではなく、Poll が失敗する（ADR 0010）。
func TestPollFailsWhenAConfiguredStateIsMissing(t *testing.T) {
	cfg := project3
	cfg.Working = Names{"Doing"} // Project にない State
	f := &fakeGh{t: t, responses: []string{"items.json"}}
	tr, _ := New(cfg, f.run)

	_, err := tr.Poll(context.Background())

	if err == nil || !strings.Contains(err.Error(), `"Doing"`) || !strings.Contains(err.Error(), "working") || !strings.Contains(err.Error(), "Todo, In Progress, Done") {
		t.Errorf("got error %v, want one naming the missing State, the config key and the field's options", err)
	}
}

// Validate は item を取らずにフィールドだけを問い合わせ、設定した State 名があるかを確かめる。
func TestValidateChecksTheConfiguredStates(t *testing.T) {
	for _, c := range []struct {
		name  string
		ready string
		want  string // エラーに含まれる語。空ならエラーにならない
	}{
		{"ok", "Todo", ""},
		{"typo", "ToDo", `no State "ToDo"`},
	} {
		cfg := project3
		cfg.Ready = Names{c.ready}
		f := &fakeGh{t: t, responses: []string{"items.json"}} // フィールドの部分だけ読まれる
		tr, _ := New(cfg, f.run)

		err := tr.Validate(context.Background())

		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: err = %v, want one containing %q", c.name, err, c.want)
		}
		args := strings.Join(f.calls[0], " ")
		if !strings.Contains(args, "field(name: $field)") || strings.Contains(args, "items(") {
			t.Errorf("%s: Validate should query the field only: %s", c.name, args)
		}
	}
}

// Validate のあとは、Poll を呼ばなくても State を書き換えられる。
func TestValidateLearnsTheIDsForSetState(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items.json", "set-state.json"}}
	tr, _ := New(project3, f.run)
	if err := tr.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := tr.MoveToWorking(context.Background(), tracker.Issue{ID: "PVTI_x"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls[1], "option=47fc9ee4") {
		t.Errorf("MoveToWorking did not use the option learned by Validate: %q", f.calls[1])
	}
}

// Project の State は内部状態（Phase）に読み替える。1 つの Phase に複数の State を書ける。
// closed は値によらず Done、対応のないものは Other（ADR 0010）。
func TestPhaseMapsTheProjectState(t *testing.T) {
	cfg := project3
	cfg.Ready = Names{"Todo", "Backlog"}
	cfg.Working = Names{"In Progress", "Testing"}
	cfg.Done = Names{"Done"}
	tr, _ := New(cfg, nil)
	mk := func(open bool, state string) item {
		var it item
		it.Content.State = map[bool]string{true: "OPEN", false: "CLOSED"}[open]
		if state != "" {
			it.State = &name{state}
		}
		return it
	}
	for _, c := range []struct {
		it   item
		want tracker.Phase
	}{
		{mk(true, "Todo"), tracker.Ready},
		{mk(true, "Backlog"), tracker.Ready},
		{mk(true, "In Progress"), tracker.Working},
		{mk(true, "Testing"), tracker.Working},
		{mk(true, "Done"), tracker.Done}, // done に書けば、open のままでも Done
		{mk(false, "In Progress"), tracker.Done},
		{mk(false, ""), tracker.Done},
		{mk(true, "Review"), tracker.Other},
		{mk(true, ""), tracker.Other},
	} {
		if got := tr.phase(c.it); got != c.want {
			t.Errorf("phase(%s, %v) = %q, want %q", c.it.Content.State, c.it.State, got, c.want)
		}
	}
}

// done を書かなければ、open のまま Done 列にある Issue は Other。
func TestPhaseLeavesAnOpenDoneColumnAloneUnlessConfigured(t *testing.T) {
	tr, _ := New(project3, nil)
	it := item{State: &name{"Done"}}
	it.Content.State = "OPEN"
	if got := tr.phase(it); got != tracker.Other {
		t.Errorf("phase = %q, want other", got)
	}
}

// Working に複数の State を書いたら、どれも同時実行数に数え、Dispatch は先頭に移す。
func TestPollCountsEveryWorkingStateAndMovesToTheFirst(t *testing.T) {
	cfg := project3
	cfg.Working = Names{"Done", "In Progress"} // items.json には Done の open Issue はないが、名前の確認は通る
	f := &fakeGh{t: t, responses: []string{"items.json", "set-state.json"}}
	tr, _ := New(cfg, f.run)

	poll, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if poll.Working != 1 {
		t.Errorf("working = %d, want 1", poll.Working)
	}
	if err := tr.MoveToWorking(context.Background(), poll.Candidates[0]); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls[1], "option=98236657") { // Done
		t.Errorf("MoveToWorking did not move to the first working State: %q", f.calls[1])
	}
}

// Names は YAML の文字列 1 つでも配列でも読める。
func TestNamesUnmarshalScalarOrList(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("ready: Todo\nworking: [In Progress, Testing]\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Ready, Names{"Todo"}) || !slices.Equal(cfg.Working, Names{"In Progress", "Testing"}) {
		t.Errorf("ready = %v, working = %v", cfg.Ready, cfg.Working)
	}
}

func TestConfigCheckRejectsAStateInTwoPhases(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  Config
		want string // エラーに含まれる語。空ならエラーにならない
	}{
		{"ok", Config{Ready: Names{"Todo"}, Working: Names{"In Progress"}, Done: Names{"Done"}}, ""},
		{"same State twice", Config{Ready: Names{"Todo"}, Working: Names{"Todo"}}, `"Todo" is also in ready`},
		{"empty name", Config{Ready: Names{""}, Working: Names{"In Progress"}}, "ready: a State name is empty"},
		{"no working", Config{Ready: Names{"Todo"}}, "at least one"},
	} {
		err := c.cfg.Check()
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: err = %v, want one containing %q", c.name, err, c.want)
		}
	}
}

// Poll が返す Issue は、読み替えた Phase と生の State の両方を持つ。
func TestPollKeepsTheRawStateNextToThePhase(t *testing.T) {
	cfg := project3
	cfg.Repos = []string{"ynny-github/toban"}
	f := &fakeGh{t: t, responses: []string{"items-variants.json"}}
	tr, _ := New(cfg, f.run)

	got, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if w := got.WorkingIssues[0]; w.Phase != tracker.Working || w.State != "In Progress" {
		t.Errorf("working issue = %q/%q, want working/In Progress", w.Phase, w.State)
	}
	if c := got.Closed[0]; c.Phase != tracker.Done || c.State != "Todo" {
		t.Errorf("closed issue = %q/%q, want done/Todo", c.Phase, c.State)
	}
}

// worker が自分で State を移せるように、そのまま実行できるコマンドと option の ID を渡す。
func TestPreambleTellsHowToMoveTheState(t *testing.T) {
	f := &fakeGh{t: t, responses: []string{"items.json"}}
	tr, _ := New(project3, f.run)
	poll, _ := tr.Poll(context.Background())

	got := tr.Preamble(poll.Candidates[0])

	for _, want := range []string{
		"https://github.com/ynny-github/toban/issues/3",
		"gh project item-edit --project-id PVT_kwHOAouHos4BopIL --id PVTI_lAHOAouHos4BopILzhDZQyc --field-id PVTSSF_lAHOAouHos4BopILzhnIQbU --single-select-option-id <option-id>",
		"- Todo: f75ad846",
		"- In Progress: 47fc9ee4",
		"- Done: 98236657",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("preamble lacks %q:\n%s", want, got)
		}
	}
}

func TestCheckFile(t *testing.T) {
	for _, c := range []struct {
		name, fixture string
		want          string // エラーに含まれる語。空ならエラーにならない
	}{
		{"file", "contents-file.json", ""},
		{"missing", "contents-404.json", "no WORKFLOW.md"},
		{"forbidden", "contents-403.json", "HTTP 403"},
		{"directory", "contents-dir.json", "not a file"},
	} {
		f := &fakeGh{t: t, responses: []string{c.fixture}}
		tr, _ := New(project3, f.run)

		err := tr.CheckFile(context.Background(), tracker.Issue{Repo: "ynny-github/toban"}, "WORKFLOW.md")

		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: err = %v, want one containing %q", c.name, err, c.want)
		}
		// ないと分かったときだけ ErrNotFound（設定のディレクトリの WORKFLOW.md に代える合図。ADR 0011）
		if got, want := errors.Is(err, tracker.ErrNotFound), c.name == "missing"; got != want {
			t.Errorf("%s: errors.Is(err, ErrNotFound) = %v, want %v (err = %v)", c.name, got, want, err)
		}
		if args := strings.Join(f.calls[0], " "); args != "api repos/ynny-github/toban/contents/WORKFLOW.md" {
			t.Errorf("%s: gh args = %q", c.name, args)
		}
	}
}
