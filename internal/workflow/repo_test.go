package workflow

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadRepoWorkflow(t *testing.T) {
	dir := t.TempDir()
	write := func(repo, text string) {
		path := RepoWorkflowPath(dir, repo)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("o/r", "# 手順\n")
	write("o/empty", " \n\n")

	if got, err := ReadRepoWorkflow(dir, "o/r"); err != nil || got != "# 手順\n" {
		t.Errorf("ReadRepoWorkflow(o/r) = %q, %v", got, err)
	}
	if want := filepath.Join(dir, "repos", "o", "r", "WORKFLOW.md"); RepoWorkflowPath(dir, "o/r") != want {
		t.Errorf("RepoWorkflowPath = %q, want %q", RepoWorkflowPath(dir, "o/r"), want)
	}

	// なければ fs.ErrNotExist（tick が「どちらにもない」と判断する合図）。エラーにはパスが出る
	_, err := ReadRepoWorkflow(dir, "o/none")
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), filepath.Join("repos", "o", "none", "WORKFLOW.md")) {
		t.Errorf("missing: err = %v, want fs.ErrNotExist with the path", err)
	}

	// 空白だけなら誤り（worker に手順が渡らないまま起動しないように）
	if _, err := ReadRepoWorkflow(dir, "o/empty"); err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty: err = %v, want an error that is not fs.ErrNotExist", err)
	}
}

// Tracker から来たリポジトリ名で設定のディレクトリの外を読まない。
func TestReadRepoWorkflowRejectsNamesThatAreNotOwnerRepo(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKFLOW.md"), []byte("外"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"", "r", "o/", "/r", "../..", "o/../..", "o/r/x", `o\r`, "./r", "o/."} {
		if got, err := ReadRepoWorkflow(dir, repo); err == nil || errors.Is(err, fs.ErrNotExist) || got != "" {
			t.Errorf("ReadRepoWorkflow(%q) = %q, %v, want a name error", repo, got, err)
		}
	}
}
