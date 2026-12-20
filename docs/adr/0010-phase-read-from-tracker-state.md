# Tracker の State を内部状態（Phase）に読み替え、toban の動きはそれで決める

toban の動きは、Issue が Dispatch を待っているか、作業中か、終わったか、そのどれでもないかで決まる。これまでは GitHub の Tracker が State 名の文字列比較とラベル・assignee の判定を一度に行い、その結果（Candidates、Working の数、継続の対象、closed）を tick に渡していた。Tracker によらない表現がないので、Tracker を足したり動きを足したりするたびに、State 名の扱いを個々の Tracker に書くことになる。そこで、Tracker の State を読み替えた内部状態 **Phase** を toban に入れる。

## 決めたこと

- Phase は `Ready` / `Working` / `Done` / `Other` の 4 つ。Review と人の返事待ちは区別しない。どちらも toban は触らず、継続も送らないので、動きが変わらないため。
- State の正本はこれまでどおり Tracker（ADR 0001 は維持）。Phase は Tracker の State を読み替えただけのもので、Poll のたびに付け直し、`state.json` にもどこにも保存しない。
- Tracker が自分の State を Phase に対応づける。GitHub では、closed の Issue は State の値によらず `Done`、open で `working` の State 名なら `Working`、`ready` なら `Ready`、それ以外（State が空のものを含む）は `Other`。
- toban が Tracker に書き戻すのは、Dispatch のときの Working State への移動と、起動に失敗したときの戻しだけ。これも変わらない。
- `Other` の Issue には触らない。Dispatch も継続もせず、同時実行数にも数えない。
- Tracker の生の State は `Issue.State` に残す。戻し先として要るほか、将来のフックやログで「Review にある」「Done 列にある」を区別できるようにするため。
- 起動時（`toban start` と `run`）に、設定した `ready` と `working` の State 名が Tracker に実在するかを確かめ、なければ始めない。Poll のたびにも確かめ、なければその Workflow の Poll を失敗にする。打ち間違いで Issue が黙って `Other` に落ち、Dispatch されないまま誰も気づかないのを防ぐため。
- ラベル・assignee・対象リポジトリ・将来のブロッカーなど Candidate の条件は、Phase にしない。`Ready` の Issue に掛けて Candidate を選び、`Working` の Issue に掛けて継続の対象を選ぶ条件として扱う。同時実行数は条件によらず `Working` の数で数え、closed の片付けは対象リポジトリだけを見る（ADR 0009）。

## Considered Options

- **Review と人の返事待ちを別の Phase にする**：区別しても toban の動きは同じで、区別するには State 名か Issue のコメントを読む必要がある。要るときに足せばよいので採らなかった。
- **`done` の State 名も設定し、open のまま Done 列にある Issue も `Done` にする**：ADR 0009 で、終わったかどうかは closed で判断すると決めた。open のまま Done 列にある Issue は `Other` でも `Done` でも toban は何もしないので、設定を増やさなかった。
- **Phase を `state.json` に保存する**：正本が 2 つになる（ADR 0001）。読み替えだけなら保存するものがない。
- **Poll の結果を Phase 付きの Issue の一覧にし、Candidate や継続の対象の選別を tick に移す**：選別の意味が 1 か所に集まるが、tick とそのテストの作り直しが大きい。Poll の形は変えず、各欄を Phase から導くものとして説明し直すにとどめた。Adapter（ADR 0003）を足すときに見直す。
- **State 名の確認を `MoveToWorking` のときだけにする**：Project にない名前を `working` に書くと、Dispatch で初めて失敗する。`ready` の打ち間違いは Candidate が 0 件になるだけで、どこにも現れなかった。

## Consequences

- `toban start` と `run` の起動時に、Workflow ごとに GitHub へ 1 回問い合わせる（フィールドだけを取る小さなクエリ）。ネットワークがないと起動できない。`tick` の 1 回実行は Poll の中で確かめるので、問い合わせは増えない。
- `ready` か `working` の State 名が Project になければ、その Workflow は tick のたびに失敗する（ほかの Workflow は進む）。Project 側で State の名前を変えたときも同じなので、変えたら `config.yaml` も直す。
- `Issue` に `Phase` が付くので、ログやプロンプトのテンプレートから参照できる。
- GitHub の Tracker の中では、State の読み替えが 1 つの関数に集まり、Poll の振り分けは Phase の switch になった。
