package git

import (
	"context"
	"fmt"
	"strings"
)

// MergeBaseWith returns the best common ancestor of HEAD and ref as a full
// commit object. It reads only.
func (w *Worktree) MergeBaseWith(ctx context.Context, ref string) (string, error) {
	if err := w.check(); err != nil {
		return "", err
	}
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("merge base: %w: missing revision", ErrInvalidArgument)
	}
	out, err := w.runner.run(ctx, readTimeout, "merge-base", "--end-of-options", "HEAD", ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}
