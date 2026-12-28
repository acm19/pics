package completion

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Shell represents a supported shell.
type Shell string

const (
	Bash       Shell = "bash"
	Zsh        Shell = "zsh"
	Fish       Shell = "fish"
	Powershell Shell = "powershell"
)

// normaliseShell normalises a user-supplied shell name to canonical lowercase form.
func normaliseShell(shell string) Shell {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(shell)), ".exe")
	if name == "pwsh" {
		return Powershell
	}
	return Shell(name)
}

// DetectShell detects the user's current shell from the SHELL environment variable.
func DetectShell() (Shell, error) {
	// Check SHELL environment variable
	shellPath := os.Getenv("SHELL")
	if shellPath == "" {
		if runtime.GOOS == "windows" {
			return Powershell, nil
		}
		return "", fmt.Errorf("unable to detect shell: SHELL environment variable not set")
	}

	shellName := strings.TrimSuffix(strings.ToLower(filepath.Base(shellPath)), ".exe")
	switch shellName {
	case "bash":
		return Bash, nil
	case "zsh":
		return Zsh, nil
	case "fish":
		return Fish, nil
	case "powershell", "pwsh":
		return Powershell, nil
	default:
		return "", fmt.Errorf("unsupported shell: %s", shellName)
	}
}

// GetInstallPath returns the installation path for shell completion scripts.
func GetInstallPath(shell Shell, home string) (string, error) {
	switch shell {
	case Bash:
		return filepath.Join(home, ".bash_completion.d", "pics"), nil
	case Zsh:
		return filepath.Join(home, ".zsh", "completion", "_pics"), nil
	case Fish:
		return filepath.Join(home, ".config", "fish", "completions", "pics.fish"), nil
	case Powershell:
		if runtime.GOOS == "windows" {
			return filepath.Join(home, "Documents", "WindowsPowerShell", "Scripts", "pics.ps1"), nil
		}
		return "", fmt.Errorf("powershell not supported on %s", runtime.GOOS)
	default:
		return "", fmt.Errorf("unsupported shell: %s", shell)
	}
}

// quoteBashPath wraps a file path in POSIX single quotes, escaping embedded single quotes.
func quoteBashPath(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// isBashSourceLine reports whether line is an active bash source/. statement
// targeting the exact installPath (quoted or unquoted).
func isBashSourceLine(line, installPath string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}

	var rest string
	switch {
	case strings.HasPrefix(trimmed, "source"):
		rest = trimmed[len("source"):]
	case strings.HasPrefix(trimmed, "."):
		rest = trimmed[len("."):]
	default:
		return false
	}

	// Require at least one horizontal whitespace character after "source" or ".".
	if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
		return false
	}

	arg := strings.TrimSpace(rest)
	if arg == "" {
		return false
	}

	return arg == installPath ||
		arg == quoteBashPath(installPath) ||
		arg == `"`+installPath+`"` ||
		arg == fmt.Sprintf("%q", installPath)
}
