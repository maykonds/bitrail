//go:build !windows

package worktree

import "os"

func createPlatformLink(target, linkPath string) error {
	return os.Symlink(target, linkPath)
}
