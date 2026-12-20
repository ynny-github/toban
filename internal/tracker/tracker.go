// Package tracker は Issue と State を持つ外部のシステムとのインターフェースを定める。
// 型は JSON に変換できるものに限る（ADR 0003: 後から外部コマンドの Adapter を足せるように）。
package tracker

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound は、CheckFile で確かめたファイルがデフォルトブランチにないことを表す。
// API のエラーで確かめられなかったときは返さない（ADR 0011: ないと分かったときだけ、設定のディレクトリの WORKFLOW.md に代える）。
var ErrNotFound = errors.New("not found")

// Phase は、toban が動きを決めるために Tracker の State を読み替えた内部状態（ADR 0010）。
// 正本は Tracker の State のままで（ADR 0001）、Tracker が Poll のたびに対応づけ、どこにも保存しない。
// Review と人の返事待ちは区別しない（toban の動きが変わらないため）。
type Phase string

const (
	// Other は Ready・Working・Done のどれにも対応しない State。toban は触らない
	Other Phase = "other"
	// Ready は Dispatch を待っている State（Ready State）。ラベルなど Candidate の条件はこの Phase に掛ける
	Ready Phase = "ready"
	// Working は Dispatch されて作業中の State（Working State）。この Phase の Issue の数を同時実行数として数える
	Working Phase = "working"
	// Done は作業が終わった Issue（Terminal State）。closed なら State の値によらず Done
	Done Phase = "done"
)

type Issue struct {
	ID     string   `json:"id"`   // Tracker の中での識別子（GitHub なら Project の item の ID）
	Repo   string   `json:"repo"` // "owner/repo"
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	URL    string   `json:"url"`
	Labels []string `json:"labels"`
	// State は取得したときの Tracker の生の State。Restore で戻す先になるほか、ログや将来のフックのために残す
	State string `json:"state"`
	// Phase は State を読み替えた内部状態
	Phase Phase `json:"phase"`
	// ClosedAt は Issue が closed になった時刻。open なら空
	ClosedAt time.Time `json:"closed_at,omitzero"`
}

// Poll は 1 回の問い合わせで分かった、Dispatch の判断に要るもの。各欄は Phase から導く。
type Poll struct {
	// Candidates は Phase が Ready で、Candidate の条件（対象リポジトリ、ラベル、assignee）を満たす Issue
	Candidates []Issue `json:"candidates"`
	// Working は Phase が Working の Issue の数（同時実行数として数える）。Candidate の条件は見ない
	Working int `json:"working"`
	// WorkingIssues は Phase が Working の Issue のうち、Candidate の条件を満たすもの。継続を送る対象になる
	WorkingIssues []Issue `json:"working_issues"`
	// Closed は Phase が Done の Issue。State やラベルによらず、対象リポジトリのものをすべて返す。worktree を消す対象になる
	Closed []Issue `json:"closed"`
}

type Tracker interface {
	// Validate は、設定した Ready と Working の State 名が Tracker に実在するかを確かめる。起動時に呼ぶ。
	// 打ち間違えた名前のまま Issue が黙って Other に落ちるのを防ぐ（ADR 0010）。
	Validate(ctx context.Context) error
	// Poll は Issue を集め、State を Phase に読み替えて振り分ける。設定した State 名が実在しなければエラーを返す。
	Poll(ctx context.Context) (Poll, error)
	// MoveToWorking は Issue を Working State に移す。Poll のあとに呼ぶ。
	MoveToWorking(ctx context.Context, issue Issue) error
	// Restore は Issue を Poll で取得したときの State に戻す。
	Restore(ctx context.Context, issue Issue) error
	// CheckFile は Issue のリポジトリのデフォルトブランチに path のファイルがあるか確かめる。
	// ないと分かれば ErrNotFound を包んだエラーを、確かめられなければそれ以外のエラーを返す。
	CheckFile(ctx context.Context, issue Issue, path string) error
	// Preamble は worker に渡すプロンプトの前置き（State の移し方など）を返す。
	Preamble(issue Issue) string
}
