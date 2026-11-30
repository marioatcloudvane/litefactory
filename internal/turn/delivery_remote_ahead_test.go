package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudvane/litefactory/internal/git"
	"github.com/cloudvane/litefactory/internal/gittest"
)

func deliveryGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Owner", "-c", "user.email=owner@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// #1561: an owner merged a PR into the remote task branch, so the retained
// checkout is behind it. Preparation must fast-forward and then push cleanly
// instead of being rejected non-fast-forward; a diverged remote is named.
func TestFollowRemoteTaskBranchBeforePreparationPush(t *testing.T) {
	for _, diverged := range []bool{false, true} {
		name := "behind"
		if diverged {
			name = "diverged"
		}
		t.Run(name, func(t *testing.T) {
			const branch = "lf/1561-task"
			repo := gittest.New(t)
			repo.Git("branch", branch)
			repo.Git("push", "--quiet", "origin", branch)
			binary, err := git.Resolve(t.Context())
			mustProgress(t, err)
			clone, err := binary.Open(t.Context(), repo.Dir)
			mustProgress(t, err)
			ensured, err := git.EnsureWorktree(t.Context(), clone, git.EnsureWorktreeOptions{Dir: filepath.Join(t.TempDir(), "task"), Branch: branch, BaseBranch: gittest.DefaultBranch})
			mustProgress(t, err)
			tree := ensured.Worktree
			mustProgress(t, os.WriteFile(filepath.Join(tree.Path(), "change.txt"), []byte("factory change\n"), 0600))
			deliveryGit(t, tree.Path(), "add", "change.txt")
			deliveryGit(t, tree.Path(), "commit", "--quiet", "-m", "Factory change")
			mustProgress(t, tree.Push(t.Context(), "origin"))

			owner := filepath.Join(t.TempDir(), "owner")
			deliveryGit(t, filepath.Dir(owner), "clone", "--quiet", "--branch", branch, repo.Origin, owner)
			mustProgress(t, os.WriteFile(filepath.Join(owner, "owner.txt"), []byte("owner fix\n"), 0600))
			deliveryGit(t, owner, "add", "owner.txt")
			deliveryGit(t, owner, "commit", "--quiet", "-m", "Owner conflict resolution")
			deliveryGit(t, owner, "push", "--quiet", "origin", "HEAD:refs/heads/"+branch)
			ownerHead := deliveryGit(t, owner, "rev-parse", "HEAD")
			if diverged {
				mustProgress(t, os.WriteFile(filepath.Join(tree.Path(), "local.txt"), []byte("local only\n"), 0600))
				deliveryGit(t, tree.Path(), "add", "local.txt")
				deliveryGit(t, tree.Path(), "commit", "--quiet", "-m", "Local only")
			}
			before := deliveryGit(t, tree.Path(), "rev-parse", "HEAD")
			mustProgress(t, clone.Fetch(t.Context(), "origin"))

			err = followRemoteTaskBranch(t.Context(), tree, "origin", branch, git.Author{Name: "Test", Email: "test@example.invalid"})
			if diverged {
				if err == nil || !strings.Contains(err.Error(), ownerHead) {
					t.Fatalf("diverged remote not named: %v", err)
				}
				if head := deliveryGit(t, tree.Path(), "rev-parse", "HEAD"); head != before {
					t.Fatalf("a refused fast-forward moved HEAD to %s", head)
				}
				return
			}
			mustProgress(t, err)
			if err := tree.Push(t.Context(), "origin"); err != nil {
				t.Fatalf("preparation push after an owner commit on the task branch: %v", err)
			}
			if got := deliveryGit(t, repo.Origin, "rev-parse", "refs/heads/"+branch); got != ownerHead {
				t.Fatalf("remote task branch at %s, want the owner commit %s kept", got, ownerHead)
			}
		})
	}
}
