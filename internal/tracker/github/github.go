// Package github は GitHub Project の State で Issue を管理する Tracker。
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ynny-github/toban/internal/tracker"
)

type Config struct {
	Project    string `yaml:"project"`     // Project の URL
	StateField string `yaml:"state_field"` // State を表す single select のフィールド名
	// Ready、Working、Done は、それぞれの Phase に読み替える State 名（ADR 0010）。1 つの Phase に複数書ける。
	// Working の先頭は Dispatch のときに移す先。Done は書かなくても closed の Issue は Done
	Ready    Names    `yaml:"ready"`
	Working  Names    `yaml:"working"`
	Done     Names    `yaml:"done"`
	Label    string   `yaml:"label"`
	Assignee string   `yaml:"assignee"`
	Repos    []string `yaml:"repos"` // 空ならすべてのリポジトリ
}

// Names は State 名の並び。YAML では文字列 1 つ（`ready: Todo`）でも配列（`ready: [Todo, Backlog]`）でも書ける。
type Names []string

func (n *Names) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		var s string
		if err := node.Decode(&s); err != nil {
			return err
		}
		*n = Names{s}
		return nil
	}
	var ss []string
	if err := node.Decode(&ss); err != nil {
		return err
	}
	*n = ss
	return nil
}

// phases は Phase ごとの設定キーと State 名を、設定ファイルの順に返す。
func (c Config) phases() []struct {
	key   string
	phase tracker.Phase
	names Names
} {
	return []struct {
		key   string
		phase tracker.Phase
		names Names
	}{
		{"ready", tracker.Ready, c.Ready},
		{"working", tracker.Working, c.Working},
		{"done", tracker.Done, c.Done},
	}
}

// Check は State 名の設定を確かめる。ready と working は 1 つ以上要り、空の名前と、2 つの Phase に同じ名前を書くことは誤り。
func (c Config) Check() error {
	if len(c.Ready) == 0 || len(c.Working) == 0 {
		return fmt.Errorf("ready and working: at least one State name each")
	}
	seen := map[string]string{}
	for _, p := range c.phases() {
		for _, name := range p.names {
			if name == "" {
				return fmt.Errorf("%s: a State name is empty", p.key)
			}
			if prev, ok := seen[name]; ok && prev != p.key {
				return fmt.Errorf("%s: State %q is also in %s; a State maps to one Phase", p.key, name, prev)
			}
			seen[name] = p.key
		}
	}
	return nil
}

// Runner は gh コマンドを引数つきで実行し、標準出力を返す。
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Command は bin（gh の実行ファイル）を起動する Runner を返す。
// GraphQL のエラーでも応答は標準出力に出るので、エラーと一緒に返す。
func Command(bin string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, bin, args...).Output()
	}
}

type Tracker struct {
	cfg       Config
	run       Runner
	ownerType string // "user" か "organization"
	login     string
	number    int

	// Validate か Poll で分かった、State を書き換えるのに要る ID
	projectID string
	fieldID   string
	options   map[string]string // State の名前 → option の ID
	states    []string          // Project での State の並び順
}

func New(cfg Config, run Runner) (*Tracker, error) {
	t := &Tracker{cfg: cfg, run: run}
	u, err := url.Parse(cfg.Project)
	if err != nil {
		return nil, fmt.Errorf("github tracker: project %q: %w", cfg.Project, err)
	}
	// https://github.com/users/<login>/projects/<n> か https://github.com/orgs/<login>/projects/<n>
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if u.Host != "github.com" || len(p) != 4 || p[2] != "projects" {
		return nil, fmt.Errorf("github tracker: project %q is not a GitHub Project URL", cfg.Project)
	}
	switch p[0] {
	case "users":
		t.ownerType = "user"
	case "orgs":
		t.ownerType = "organization"
	default:
		return nil, fmt.Errorf("github tracker: project %q is not a GitHub Project URL", cfg.Project)
	}
	t.login = p[1]
	if t.number, err = strconv.Atoi(p[3]); err != nil {
		return nil, fmt.Errorf("github tracker: project %q is not a GitHub Project URL", cfg.Project)
	}
	return t, nil
}

type name struct {
	Name string `json:"name"`
}

type item struct {
	ID      string `json:"id"`
	State   *name  `json:"state"`
	Content struct {
		Number     int       `json:"number"`
		Title      string    `json:"title"`
		Body       string    `json:"body"`
		URL        string    `json:"url"`
		State      string    `json:"state"`
		ClosedAt   time.Time `json:"closedAt"`
		Repository struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"repository"`
		Labels struct {
			Nodes []name `json:"nodes"`
		} `json:"labels"`
		Assignees struct {
			Nodes []struct {
				Login string `json:"login"`
			} `json:"nodes"`
		} `json:"assignees"`
	} `json:"content"`
}

// Validate は、ready・working・done に書いた State 名が Project のフィールドの選択肢にあるかを確かめる（ADR 0010）。
// item は取らず、フィールドだけを問い合わせる。
func (t *Tracker) Validate(ctx context.Context) error {
	var data struct {
		Owner struct {
			ProjectV2 struct {
				ID    string `json:"id"`
				Field *field `json:"field"`
			} `json:"projectV2"`
		} `json:"owner"`
	}
	if err := t.graphql(ctx, &data,
		"-f", "query="+fmt.Sprintf(fieldQuery, t.ownerType),
		"-f", "login="+t.login,
		"-F", "number="+strconv.Itoa(t.number),
		"-f", "field="+t.cfg.StateField); err != nil {
		return err
	}
	return t.setField(data.Owner.ProjectV2.ID, data.Owner.ProjectV2.Field)
}

func (t *Tracker) Poll(ctx context.Context) (tracker.Poll, error) {
	items, err := t.fetchItems(ctx)
	if err != nil {
		return tracker.Poll{}, err
	}
	var poll tracker.Poll
	for _, it := range items {
		if it.Content.Number == 0 { // Issue 以外の item は content が空
			continue
		}
		issue := toIssue(it)
		issue.Phase = t.phase(it)
		switch issue.Phase {
		case tracker.Done: // ラベルや assignee によらず、対象リポジトリのものをすべて
			if t.inRepos(it) {
				poll.Closed = append(poll.Closed, issue)
			}
		case tracker.Working:
			poll.Working++
			if t.isCandidate(it) {
				poll.WorkingIssues = append(poll.WorkingIssues, issue)
			}
		case tracker.Ready:
			if t.isCandidate(it) {
				poll.Candidates = append(poll.Candidates, issue)
			}
		case tracker.Other: // 触らない
		}
	}
	return poll, nil
}

// phase は Project の State を内部状態に読み替える（ADR 0010）。closed は State の値によらず Done。
// open なら ready・working・done に書いた State 名で決め、どれにも当たらないもの（State が空のものを含む）は Other。
func (t *Tracker) phase(it item) tracker.Phase {
	if it.Content.State == "CLOSED" {
		return tracker.Done
	}
	if it.Content.State != "OPEN" || it.State == nil {
		return tracker.Other
	}
	for _, p := range t.cfg.phases() {
		if slices.Contains(p.names, it.State.Name) {
			return p.phase
		}
	}
	return tracker.Other
}

func toIssue(it item) tracker.Issue {
	c := it.Content
	issue := tracker.Issue{
		ID: it.ID, Repo: c.Repository.NameWithOwner, Number: c.Number,
		Title: c.Title, Body: c.Body, URL: c.URL, ClosedAt: c.ClosedAt,
	}
	if it.State != nil { // closed の Issue は State が空のこともある
		issue.State = it.State.Name
	}
	for _, l := range c.Labels.Nodes {
		issue.Labels = append(issue.Labels, l.Name)
	}
	return issue
}

// field は State を表す single select のフィールド。
type field struct {
	ID      string `json:"id"`
	Options []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"options"`
}

// setField は Project とフィールドの ID と選択肢を覚え、ready・working・done に書いた State 名が選択肢にあるかを確かめる。
// なければ、打ち間違いで Issue が黙って Other に落ちないよう、エラーにする（ADR 0010）。
func (t *Tracker) setField(projectID string, f *field) error {
	if f == nil || f.ID == "" {
		return fmt.Errorf("github tracker: %s has no single select field %q", t.cfg.Project, t.cfg.StateField)
	}
	t.projectID, t.fieldID, t.options, t.states = projectID, f.ID, map[string]string{}, nil
	for _, o := range f.Options {
		t.options[o.Name] = o.ID
		t.states = append(t.states, o.Name)
	}
	for _, p := range t.cfg.phases() {
		for _, name := range p.names {
			if _, ok := t.options[name]; !ok {
				return fmt.Errorf("github tracker: %s has no State %q in field %q (check %s in config.yaml; the field has: %s)",
					t.cfg.Project, name, t.cfg.StateField, p.key, strings.Join(t.states, ", "))
			}
		}
	}
	return nil
}

// fetchItems は Project の item をすべてのページから集め、State の書き換えに要る ID も覚える。
func (t *Tracker) fetchItems(ctx context.Context) ([]item, error) {
	var items []item
	cursor := ""
	for {
		var data struct {
			Owner struct {
				ProjectV2 struct {
					ID    string `json:"id"`
					Field *field `json:"field"`
					Items struct {
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []item `json:"nodes"`
					} `json:"items"`
				} `json:"projectV2"`
			} `json:"owner"`
		}
		args := []string{
			"-f", "query=" + fmt.Sprintf(itemsQuery, t.ownerType),
			"-f", "login=" + t.login,
			"-F", "number=" + strconv.Itoa(t.number),
			"-f", "field=" + t.cfg.StateField,
		}
		if cursor != "" {
			args = append(args, "-f", "cursor="+cursor)
		}
		if err := t.graphql(ctx, &data, args...); err != nil {
			return nil, err
		}
		p := data.Owner.ProjectV2
		if err := t.setField(p.ID, p.Field); err != nil {
			return nil, err
		}
		items = append(items, p.Items.Nodes...)
		if !p.Items.PageInfo.HasNextPage {
			return items, nil
		}
		cursor = p.Items.PageInfo.EndCursor
	}
}

func (t *Tracker) inRepos(it item) bool {
	return len(t.cfg.Repos) == 0 || slices.Contains(t.cfg.Repos, it.Content.Repository.NameWithOwner)
}

func (t *Tracker) isCandidate(it item) bool {
	c := it.Content
	if !t.inRepos(it) {
		return false
	}
	hasLabel := slices.Contains(c.Labels.Nodes, name{t.cfg.Label})
	hasAssignee := slices.ContainsFunc(c.Assignees.Nodes, func(a struct {
		Login string `json:"login"`
	}) bool {
		return a.Login == t.cfg.Assignee
	})
	return hasLabel && hasAssignee
}

// graphql は `gh api graphql` を実行し、応答の data を out に読み込む。
// gh は GraphQL のエラーでも応答の JSON を標準出力に出し、終了コード 1 で終わる。
func (t *Tracker) graphql(ctx context.Context, out any, args ...string) error {
	stdout, runErr := t.run(ctx, append([]string{"api", "graphql"}, args...)...)
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(stdout, &resp); err != nil {
		if runErr != nil {
			return fmt.Errorf("gh api graphql: %w", runErr)
		}
		return fmt.Errorf("gh api graphql: unreadable output: %w", err)
	}
	if len(resp.Errors) > 0 {
		return fmt.Errorf("gh api graphql: %s", resp.Errors[0].Message)
	}
	return json.Unmarshal(resp.Data, out)
}

func (t *Tracker) MoveToWorking(ctx context.Context, issue tracker.Issue) error {
	return t.setState(ctx, issue, t.cfg.Working[0])
}

func (t *Tracker) Restore(ctx context.Context, issue tracker.Issue) error {
	return t.setState(ctx, issue, issue.State)
}

func (t *Tracker) setState(ctx context.Context, issue tracker.Issue, state string) error {
	option, ok := t.options[state]
	if !ok {
		return fmt.Errorf("github tracker: %s has no State %q in field %q (call Poll first)", t.cfg.Project, state, t.cfg.StateField)
	}
	var data struct{}
	if err := t.graphql(ctx, &data,
		"-f", "query="+setStateMutation,
		"-f", "project="+t.projectID,
		"-f", "item="+issue.ID,
		"-f", "field="+t.fieldID,
		"-f", "option="+option); err != nil {
		return fmt.Errorf("github tracker: move %s#%d to %q: %w", issue.Repo, issue.Number, state, err)
	}
	return nil
}

func (t *Tracker) CheckFile(ctx context.Context, issue tracker.Issue, path string) error {
	endpoint := "repos/" + issue.Repo + "/contents/" + path // ref を省くとデフォルトブランチ
	stdout, runErr := t.run(ctx, "api", endpoint)
	var resp struct {
		Type    string `json:"type"`
		Status  string `json:"status"` // エラーの応答にだけある
		Message string `json:"message"`
	}
	if err := json.Unmarshal(stdout, &resp); err != nil { // ディレクトリは配列で返る
		if runErr != nil {
			return fmt.Errorf("gh api %s: %w", endpoint, runErr)
		}
		return fmt.Errorf("github tracker: %s/%s is not a file", issue.Repo, path)
	}
	switch {
	case resp.Status == "404":
		return fmt.Errorf("github tracker: %s has no %s on its default branch: %w", issue.Repo, path, tracker.ErrNotFound)
	case resp.Status != "":
		return fmt.Errorf("gh api %s: %s (HTTP %s)", endpoint, resp.Message, resp.Status)
	case runErr != nil:
		return fmt.Errorf("gh api %s: %w", endpoint, runErr)
	case resp.Type != "file":
		return fmt.Errorf("github tracker: %s/%s is not a file", issue.Repo, path)
	}
	return nil
}

func (t *Tracker) Preamble(issue tracker.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "この Issue（%s）の状態は、GitHub Project（%s）のフィールド「%s」で管理されている。", issue.URL, t.cfg.Project, t.cfg.StateField)
	fmt.Fprintf(&b, "toban がこの Issue を「%s」に移してから、あなたを起動した。\n\n", t.cfg.Working[0])
	b.WriteString("状態を移すときは、次のコマンドの <option-id> を下の一覧の ID に置き換えて実行する。\n\n")
	fmt.Fprintf(&b, "gh project item-edit --project-id %s --id %s --field-id %s --single-select-option-id <option-id>\n\n", t.projectID, issue.ID, t.fieldID)
	for _, s := range t.states {
		fmt.Fprintf(&b, "- %s: %s\n", s, t.options[s])
	}
	return b.String()
}
