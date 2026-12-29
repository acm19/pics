package pics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileStats defines the interface for file and directory statistics
type FileStats interface {
	// ValidateDirectories checks if source and target directories exist
	ValidateDirectories(sourceDir, targetDir string) error
	// GetFileCount returns the number of supported media files in a directory recursively
	GetFileCount(dir string) (int, error)
	// GetUnsupportedFiles returns a list of unsupported files in a directory recursively
	GetUnsupportedFiles(dir string) ([]string, error)
}

// fileStats implements the FileStats interface
type fileStats struct {
	extensions Extensions
}

// NewFileStats creates a new FileStats instance
func NewFileStats() FileStats {
	return &fileStats{
		extensions: NewExtensions(),
	}
}

// ValidateDirectories checks that source and target directories exist and do not overlap
func (f *fileStats) ValidateDirectories(sourceDir, targetDir string) error {
	sourceInfo, err := os.Stat(sourceDir)
	if err != nil || !sourceInfo.IsDir() {
		return fmt.Errorf("SOURCE_DIR is not a valid directory: %s", sourceDir)
	}
	targetInfo, err := os.Stat(targetDir)
	if err != nil || !targetInfo.IsDir() {
		return fmt.Errorf("TARGET_DIR is not a valid directory: %s", targetDir)
	}

	absSource := resolveDirPath(sourceDir)
	absTarget := resolveDirPath(targetDir)

	if os.SameFile(sourceInfo, targetInfo) || absSource == absTarget {
		return fmt.Errorf("SOURCE_DIR and TARGET_DIR must not be the same directory: %s", absSource)
	}
	if hasAncestorSameFile(absTarget, sourceInfo) || isSubpath(absSource, absTarget) {
		return fmt.Errorf("TARGET_DIR (%s) must not be inside SOURCE_DIR (%s)", absTarget, absSource)
	}
	if hasAncestorSameFile(absSource, targetInfo) || isSubpath(absTarget, absSource) {
		return fmt.Errorf("SOURCE_DIR (%s) must not be inside TARGET_DIR (%s)", absSource, absTarget)
	}

	return nil
}

// resolveDirPath returns an absolute, symlink-resolved path when possible,
// falling back gracefully to a cleaned path.
func resolveDirPath(path string) string {
	cleaned := filepath.Clean(path)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}

// hasAncestorSameFile walks the parent chain of path and reports whether any
// strict ancestor refers to the same directory inode as ancestorInfo. This
// catches symlinks, case-insensitive filesystems (APFS/NTFS), and bind mounts.
func hasAncestorSameFile(path string, ancestorInfo os.FileInfo) bool {
	cur := filepath.Clean(path)
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		if info, err := os.Stat(parent); err == nil && os.SameFile(info, ancestorInfo) {
			return true
		}
		cur = parent
	}
}

// resolveWalkRoot resolves a symlinked root directory before calling filepath.Walk
// so symlinked SOURCE_DIR paths behave consistently with or without a trailing slash.
func resolveWalkRoot(dir string) string {
	clean := filepath.Clean(dir)
	if info, err := os.Lstat(clean); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			return filepath.Clean(resolved)
		}
	}
	return clean
}

// isSubpath reports whether child is strictly nested inside parent.
// Both parent and child must be cleaned absolute paths.
func isSubpath(parent, child string) bool {
	prefix := parent
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return len(child) > len(prefix) && strings.HasPrefix(child, prefix)
}

// GetFileCount counts all valid supported media files in a directory tree,
// excluding dot files, non-regular files, and 0-byte files
func (f *fileStats) GetFileCount(dir string) (int, error) {
	count := 0
	walkRoot := resolveWalkRoot(dir)
	err := filepath.Walk(walkRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip dot files and dot directories, but never skip the root directory itself
		if filepath.Clean(path) != walkRoot && strings.HasPrefix(info.Name(), ".") {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if info.Mode().IsRegular() && info.Size() > 0 && f.extensions.IsSupported(path) {
			count++
		}
		return nil
	})
	return count, err
}

// GetUnsupportedFiles returns a list of unsupported regular files in a directory tree,
// excluding dot files and non-regular entries (such as symlinks)
func (f *fileStats) GetUnsupportedFiles(dir string) ([]string, error) {
	var unsupported []string
	walkRoot := resolveWalkRoot(dir)
	err := filepath.Walk(walkRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip dot files and dot directories, but never skip the root directory itself
		if filepath.Clean(path) != walkRoot && strings.HasPrefix(info.Name(), ".") {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if info.Mode().IsRegular() && !f.extensions.IsSupported(path) {
			unsupported = append(unsupported, path)
		}
		return nil
	})
	return unsupported, err
}
