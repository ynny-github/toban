# toban

トラッカー上の Issue を起点に、コーディングエージェントを自動で起動して作業を引き渡すオーケストレータ。起動したあとの作業は worker と人に任せる。トラッカーと実行側はどちらも差し替えられる。

## Language

**Tracker**:
Issue と State を持っている外部のシステム（GitHub Project、Linear、Jira など）。
_Avoid_: プロバイダ、チケットシステム

**Executor**:
Dispatch された worker を実際に起動する実行側（Orca、`claude -p` など）。作業場所の確保も Executor が受け持つ。
_Avoid_: Runner、バックエンド、エージェント

**Adapter**:
ユーザーが用意し、公開されたプロトコルで Tracker や Executor をオーケストレータにつなぐ外部プロセス。組み込みの Tracker や Executor は Adapter ではない。
_Avoid_: プラグイン、ドライバ、連携

**Issue**:
トラッカー上の 1 件の作業項目で、オーケストレータが作業を引き渡す単位。GitHub・Linear・Jira などプロバイダによらずこの名前で呼ぶ。
_Avoid_: チケット、タスク、Task

**Project**:
Issue の状態を管理する GitHub Project。Issue は Project に入っていて初めて管理対象になる。
_Avoid_: ボード、カンバン

**State**:
Project 上で Issue が今いる段階（`Todo`、`In Progress`、`Review`、`Done` など）。正本は Tracker にあり、toban は Dispatch と失敗時の戻し以外では書き換えない。Issue が closed なら、値に関係なく Terminal State とみなす。
_Avoid_: ステータス、ラベル

**Phase**:
toban が動きを決めるために State を読み替えた内部状態。`Ready` / `Working` / `Done` / `Other` の 4 つで、Tracker が Poll のたびに対応づけ、どこにも保存しない。Review と人の返事待ちは区別しない。どの State をどの Phase に当てるかは Workflow の設定（`ready` / `working` / `done`）に書き、1 つの Phase に複数の State を当てられる。Ready State は `Ready`、Working State は `Working`、Terminal State は `Done` に当たり、どれでもない State は `Other`。
_Avoid_: 内部ステータス、Stage、toban の State

**Ready State**:
Phase が `Ready` になる State。Dispatch を待っていて、Candidate はこの State からだけ選ぶ。ラベルや assignee などの条件は State ではなく、この State に掛ける条件として扱う。
_Avoid_: Active State、着手可能、Todo

**Working State**:
Phase が `Working` になる State。Dispatch されて作業中で、この State にある Issue の数を同時実行数として数える。複数あるときは、設定の先頭が Dispatch のときに移す先。
_Avoid_: 実行中、In Progress

**Terminal State**:
Issue の作業が終わったことを表す State。Phase は `Done`。closed の Issue は State の値によらずここに入り、設定の `done` に書いた State も open のままここに入る。
_Avoid_: 完了、クローズ

**Other**:
Ready・Working・Done のどれにも対応しない State にある Issue の Phase。toban は触らず、数えもしない。
_Avoid_: 不明、未対応

**Candidate**:
Dispatch してよい条件をすべて満たす Issue。Workflow の Project に入っていて、Ready State にあり、指定のラベルと assignee を持つものを指す。対象リポジトリが指定されていれば、そのリポジトリのものに限る。
_Avoid_: 対象 Issue、eligible

**Dispatch**:
Candidate の State を Working State に移し、その Issue のための worker を 1 回起動する、またはその Issue の生きたセッションに続きの指示を 1 回送ること。渡したあとの worker には関わらない。
_Avoid_: Attempt、Run、起動、割り当て

**Workflow**:
Tracker 上の 1 つの管理単位（GitHub なら Project）について、Candidate の条件、worker に渡すプロンプトのテンプレートなどをまとめた定義（Executor の設定は全 Workflow で共通）で、設定のディレクトリの `config.yaml` の `trackers:`（1 件が 1 つの Workflow）に書く。1 つの Workflow が複数のリポジトリの Issue を扱える。
_Avoid_: 設定ファイル、プロンプト、リポジトリ設定

**WORKFLOW.md**:
worker 向けの作業手順書。本来の置き場所は対象リポジトリのルートで、toban は読まず、Dispatch の前にデフォルトブランチにあることだけを確かめる。リポジトリに置けないときは、設定のディレクトリの `repos/<owner>/<repo>/WORKFLOW.md` に置く。こちらは toban が読んで、worker へのプロンプトの末尾に添える。リポジトリにあればそちらを使い、どちらにもなければ Dispatch しない。
_Avoid_: Workflow（Project 単位の定義とは別物）、プロンプト、手順書ファイル
