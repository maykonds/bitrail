//go:build windows

package worktree

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// createPlatformLink creates an NTFS Directory Junction on Windows for directories (requiring zero
// Administrator privileges, mitigating Risco 2), and falls back to os.Symlink for files.
func createPlatformLink(target, linkPath string) error {
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if info.IsDir() {
		cmd := exec.Command("cmd", "/C", "mklink", "/J", filepath.Clean(linkPath), filepath.Clean(target))
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("mklink /J: %w (%s)", err, string(out))
		}
		return nil
	}
	return os.Symlink(target, linkPath)
}
