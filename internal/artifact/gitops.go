package artifact

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// GitOps provides helper functions for Ghost to manage artifact repo
// working copies in agent workspaces. Ghost calls these before and after
// dispatching tasks to the toolbox.
//
// One bare repo per business lives at /mnt/repos/{repoID}/ (repoID = business_slug).
// Multiple agents for the same business all clone/push to the same bare repo.
// Each agent's working copy lives at /mnt/workspace/{agentID}/artifact-repo.
type GitOps struct {
	storage *Storage
}

func NewGitOps(reposDir string) *GitOps {
	return &GitOps{storage: &Storage{BaseDir: reposDir}}
}

// EnsureWorkingCopy clones or pulls the business's artifact repo into the
// agent's workspace. Returns the path to the working copy.
//
//	bare repo    = /mnt/repos/{repoID}/
//	working copy = /mnt/workspace/{agentID}/artifact-repo
//
// If the clone already exists, it pulls the latest changes.
// If not, it clones from the bare repo.
func (g *GitOps) EnsureWorkingCopy(repoID, workspaceDir string) (string, error) {
	bareRepoPath := g.storage.RepoPath(repoID)
	if _, err := os.Stat(bareRepoPath); err != nil {
		return "", fmt.Errorf("bare repo %q not found at %s: %w", repoID, bareRepoPath, err)
	}

	workDir := filepath.Join(workspaceDir, "artifact-repo")
	gitDir := filepath.Join(workDir, ".git")

	if _, err := os.Stat(gitDir); err == nil {
		slog.Debug("pulling artifact repo", "repo_id", repoID, "work_dir", workDir)
		if err := gitExec(workDir, "pull", "--ff-only", "origin", "main"); err != nil {
			slog.Warn("pull failed, resetting working copy", "repo_id", repoID, "error", err)
			_ = os.RemoveAll(workDir)
			return g.cloneFresh(bareRepoPath, workDir, repoID)
		}
		return workDir, nil
	}

	return g.cloneFresh(bareRepoPath, workDir, repoID)
}

func (g *GitOps) cloneFresh(bareRepoPath, workDir, repoID string) (string, error) {
	slog.Debug("cloning artifact repo", "repo_id", repoID, "work_dir", workDir)
	if err := os.MkdirAll(filepath.Dir(workDir), 0o755); err != nil {
		return "", fmt.Errorf("create workspace parent: %w", err)
	}
	cloneURL := "file://" + bareRepoPath
	if err := gitExec("", "clone", cloneURL, workDir); err != nil {
		return "", fmt.Errorf("clone artifact repo: %w", err)
	}
	return workDir, nil
}

// CommitAndPush stages all changes, commits with the given message/author,
// and pushes to the bare repo. Returns true if a commit was created (i.e.,
// there were changes), false if the working tree was clean.
func (g *GitOps) CommitAndPush(workDir, message, author string) (bool, error) {
	if err := gitExec(workDir, "add", "-A"); err != nil {
		return false, fmt.Errorf("git add: %w", err)
	}

	err := gitExec(workDir, "diff", "--cached", "--quiet")
	if err == nil {
		slog.Debug("no changes to commit", "work_dir", workDir)
		return false, nil
	}

	if message == "" {
		message = "Agent artifact update"
	}
	authorFlag := fmt.Sprintf("%s <%s@agent>", author, author)

	if err := gitExec(workDir, "commit", "-m", message, "--author", authorFlag); err != nil {
		return false, fmt.Errorf("git commit: %w", err)
	}

	if err := gitExec(workDir, "push", "origin", "main"); err != nil {
		slog.Warn("push failed, attempting rebase", "work_dir", workDir, "error", err)
		if err := gitExec(workDir, "pull", "--rebase", "origin", "main"); err != nil {
			return false, fmt.Errorf("git pull --rebase: %w", err)
		}
		if err := gitExec(workDir, "push", "origin", "main"); err != nil {
			return false, fmt.Errorf("git push after rebase: %w", err)
		}
	}

	slog.Info("artifact changes committed and pushed", "work_dir", workDir, "author", author)
	return true, nil
}

// WorkingCopyPath returns the expected path for the artifact repo working copy
// within an agent's workspace.
func WorkingCopyPath(workspaceDir string) string {
	return filepath.Join(workspaceDir, "artifact-repo")
}

func gitExec(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=ghost-agent",
		"GIT_AUTHOR_EMAIL=ghost@agent",
		"GIT_COMMITTER_NAME=ghost-agent",
		"GIT_COMMITTER_EMAIL=ghost@agent",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}
