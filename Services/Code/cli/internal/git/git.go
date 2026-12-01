package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"argus-code/internal/safety"
	"argus-code/internal/secrets"
)

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	res := strings.TrimRight(out.String(), "\n")
	if err != nil {
		if errb.Len() > 0 {
			return res, fmt.Errorf("%s", strings.TrimSpace(errb.String()))
		}
		return res, err
	}
	return res, nil
}

func IsRepo(dir string) bool {
	_, err := run(context.Background(), dir, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

func Root(dir string) string {
	out, err := run(context.Background(), dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return dir
	}
	return out
}

func Status(dir string) (string, error) {
	return run(context.Background(), dir, "status", "--short", "--branch")
}

func Diff(dir string, staged bool) (string, error) {
	if staged {
		return run(context.Background(), dir, "diff", "--cached")
	}
	return run(context.Background(), dir, "diff")
}

func Branch(dir string) string {
	out, err := run(context.Background(), dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

func RemoteURL(dir string) string {
	out, _ := run(context.Background(), dir, "remote", "get-url", "origin")
	return out
}

func CurrentCommit(dir string) string {
	out, _ := run(context.Background(), dir, "rev-parse", "--short", "HEAD")
	return out
}

func Add(ctx context.Context, dir string, paths ...string) error {
	args := append([]string{"add", "--"}, paths...)
	_, err := run(ctx, dir, args...)
	return err
}

func Commit(ctx context.Context, dir, message string) error {
	if strings.TrimSpace(message) == "" {
		return fmt.Errorf("empty commit message")
	}
	if hits := secrets.ScanSecrets(message); len(hits) > 0 {
		return fmt.Errorf("refusing commit: message contains secret-like content")
	}
	_, err := run(ctx, dir, "commit", "-m", message)
	return err
}

func IsProtectedBranch(branch string) bool {
	low := strings.ToLower(branch)
	return low == "main" || low == "master" || low == "trunk" || strings.HasPrefix(low, "release")
}

func Push(ctx context.Context, dir string, opts PushOptions) error {
	branch := Branch(dir)
	if branch == "" {
		return fmt.Errorf("not on a branch")
	}
	args := []string{"push"}
	if opts.Remote == "" {
		opts.Remote = "origin"
	}
	if opts.Force {
		return fmt.Errorf("force push is disabled")
	}
	if opts.SetUpstream {
		args = append(args, "-u")
	}
	args = append(args, opts.Remote, branch)
	if IsProtectedBranch(branch) && !opts.AllowProtected {
		return fmt.Errorf("refusing to push protected branch %q without explicit approval", branch)
	}
	if err := scanStagedAndTracked(dir); err != nil {
		return err
	}
	_, err := run(ctx, dir, args...)
	return err
}

type PushOptions struct {
	Remote         string
	SetUpstream    bool
	Force          bool
	AllowProtected bool
}

func scanStagedAndTracked(dir string) error {
	out, _ := run(context.Background(), dir, "diff", "--cached")
	if hits := secrets.ScanSecrets(out); len(hits) > 0 {
		return fmt.Errorf("refusing to push: staged changes contain secret-like content")
	}
	branch := Branch(dir)
	if rangeDiff, err := run(context.Background(), dir, "diff", "origin/"+branch+"..HEAD"); err == nil {
		if hits := secrets.ScanSecrets(rangeDiff); len(hits) > 0 {
			return fmt.Errorf("refusing to push: committed changes contain secret-like content")
		}
	} else if headDiff, err2 := run(context.Background(), dir, "diff", "HEAD"); err2 == nil {
		if hits := secrets.ScanSecrets(headDiff); len(hits) > 0 {
			return fmt.Errorf("refusing to push: changes contain secret-like content")
		}
	}
	return nil
}

func ScanWorkingTree(dir string) []string {
	var hits []string
	root := Root(dir)
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		base := info.Name()
		if base == ".env" || strings.HasPrefix(base, ".env.") {
			if tracked(root, p) {
				hits = append(hits, "tracked secret file: "+p)
			}
		}
		return nil
	})
	return hits
}

func tracked(root, p string) bool {
	out, err := run(context.Background(), root, "ls-files", "--error-unmatch", p)
	return err == nil && out != ""
}

func IsGitTracked(dir, p string) bool { return tracked(Root(dir), p) }

func CommitAll(ctx context.Context, dir, message string) error {
	if _, err := run(ctx, dir, "add", "-A", ":!.env", ":!.env.*"); err != nil {
		return err
	}
	stagedDiff, _ := run(ctx, dir, "diff", "--cached")
	if hits := safety.ScanSecrets(stagedDiff); len(hits) > 0 {
		_, _ = run(ctx, dir, "reset")
		return fmt.Errorf("refusing commit: secret-like content detected")
	}
	return Commit(ctx, dir, message)
}

func run2(ctx context.Context, dir, a, b, c string) error {
	_, err := run(ctx, dir, a, b, c)
	return err
}
func CreateBranch(ctx context.Context, dir, name string) error {
	_, err := run(ctx, dir, "checkout", "-b", name)
	return err
}

func Checkout(ctx context.Context, dir, name string) error {
	_, err := run(ctx, dir, "checkout", name)
	return err
}

func Init(ctx context.Context, dir string) error {
	_, err := run(ctx, dir, "init")
	return err
}

func SetRemote(ctx context.Context, dir, name, url string) error {
	if name == "" {
		name = "origin"
	}
	_, err := run(ctx, dir, "remote", "add", name, url)
	if err != nil {
		_, err = run(ctx, dir, "remote", "set-url", name, url)
	}
	return err
}
