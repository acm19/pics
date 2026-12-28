package completion

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// NewUninstallCmd creates the uninstall-autocomplete command.
func NewUninstallCmd() *cobra.Command {
	var shellFlag string

	cmd := &cobra.Command{
		Use:   "uninstall-autocomplete",
		Short: "Uninstall shell completion for pics",
		Long:  `Uninstall shell completion script for the pics CLI.`,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("failed to get home directory: %w", err)
			}
			return runUninstall(shellFlag, home)
		},
	}

	cmd.Flags().StringVarP(&shellFlag, "shell", "s", "", "Shell to uninstall completion from (bash, zsh, fish, powershell). Auto-detected if not specified.")

	return cmd
}

func runUninstall(shellFlag string, home string) error {
	// Determine shell
	var shell Shell
	var err error

	if strings.TrimSpace(shellFlag) != "" {
		shell = normaliseShell(shellFlag)
	} else {
		shell, err = DetectShell()
		if err != nil {
			return fmt.Errorf("failed to detect shell: %w\nSpecify shell explicitly with --shell flag", err)
		}
	}

	// Get installation path
	installPath, err := GetInstallPath(shell, home)
	if err != nil {
		return err
	}

	// Check if completion is installed
	if _, err := os.Stat(installPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("completion not installed for %s (expected at %s)", shell, installPath)
		}
		return fmt.Errorf("failed to inspect completion file %s: %w", installPath, err)
	}

	// Remove completion file before updating shell configuration
	if err := os.Remove(installPath); err != nil {
		return fmt.Errorf("failed to remove completion file: %w", err)
	}

	// Disable auto-load for bash
	if shell == Bash {
		bashCompletionFile := filepath.Join(home, ".bash_completion")
		if err := disableBashAutoLoad(bashCompletionFile, installPath); err != nil {
			// Non-fatal: warn but continue
			fmt.Printf("Warning: could not disable auto-load: %v\n", err)
		}
	}

	fmt.Printf("Shell completion uninstalled successfully for %s\n", shell)
	fmt.Printf("Removed: %s\n", installPath)

	// Print shell-specific cleanup instructions
	printCleanupInstructions(shell)

	return nil
}

func printCleanupInstructions(shell Shell) {
	switch shell {
	case Bash:
		fmt.Println("\nRestart your shell to complete removal.")

	case Zsh:
		fmt.Println("\nRestart your shell to complete removal.")

	case Fish:
		fmt.Println("\nRestart fish to complete removal: exec fish")

	case Powershell:
		fmt.Println("\nYou may want to remove the source line from your PowerShell profile")
	}
}

// disableBashAutoLoad removes exact active source lines for installPath from the bash completion file.
// bashCompletionFile is injected for testability (production: ~/.bash_completion).
func disableBashAutoLoad(bashCompletionFile, installPath string) error {
	info, err := os.Stat(bashCompletionFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // Nothing to remove
		}
		return err
	}

	content, err := os.ReadFile(bashCompletionFile)
	if err != nil {
		return err
	}

	// Remove only active source/. lines matching the exact installPath
	lines := strings.Split(string(content), "\n")
	newLines := make([]string, 0, len(lines))
	removed := false
	for _, line := range lines {
		if isBashSourceLine(line, installPath) {
			removed = true
			continue
		}
		newLines = append(newLines, line)
	}

	if !removed {
		return nil
	}

	return os.WriteFile(bashCompletionFile, []byte(strings.Join(newLines, "\n")), info.Mode().Perm())
}
