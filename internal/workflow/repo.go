package workflow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RepoWorkflowPath は、対象リポジトリに置けない WORKFLOW.md を設定のディレクトリに置くときの場所を返す（ADR 0011）。
// repo は "owner/repo"。
func RepoWorkflowPath(dir, repo string) string {
	return filepath.Join(dir, "repos", filepath.FromSlash(repo), "WORKFLOW.md")
}

// ReadRepoWorkflow は、設定のディレクトリ dir の repos/<owner>/<repo>/WORKFLOW.md を読む。
// ファイルがなければ fs.ErrNotExist を包んだエラーを返す（os.ReadFile のまま）。中身が空白だけなら誤りにする。
func ReadRepoWorkflow(dir, repo string) (string, error) {
	if err := checkRepoName(repo); err != nil {
		return "", err
	}
	path := RepoWorkflowPath(dir, repo)
	src, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(src)) == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return string(src), nil
}

// checkRepoName は、Tracker から来た "owner/repo" がそのままパスの 2 階層として使えることを確かめる
// （区切りと `.`・`..` を含む名前で、設定のディレクトリの外を読まないため）。
func checkRepoName(repo string) error {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.ContainsAny(repo, `\`) || strings.Contains(name, "/") ||
		owner == "." || owner == ".." || name == "." || name == ".." {
		return fmt.Errorf("repository %q is not owner/repo", repo)
	}
	return nil
}
