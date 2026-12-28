package completion

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestDetectShell(t *testing.T) {
	originalShell := os.Getenv("SHELL")
	defer func() {
		if originalShell != "" {
			os.Setenv("SHELL", originalShell)
		} else {
			os.Unsetenv("SHELL")
		}
	}()

	tests := []struct {
		name      string
		shellEnv  string
		want      Shell
		wantErr   bool
		skipOnWin bool
	}{
		{
			name:      "detect bash",
			shellEnv:  "/bin/bash",
			want:      Bash,
			wantErr:   false,
			skipOnWin: true,
		},
		{
			name:      "detect zsh",
			shellEnv:  "/usr/bin/zsh",
			want:      Zsh,
			wantErr:   false,
			skipOnWin: true,
		},
		{
			name:      "detect fish",
			shellEnv:  "/usr/local/bin/fish",
			want:      Fish,
			wantErr:   false,
			skipOnWin: true,
		},
		{
			name:      "detect uppercase bash with exe suffix",
			shellEnv:  "/usr/bin/BASH.EXE",
			want:      Bash,
			wantErr:   false,
			skipOnWin: false,
		},
		{
			name:      "detect lowercase zsh with exe suffix",
			shellEnv:  "/usr/bin/zsh.exe",
			want:      Zsh,
			wantErr:   false,
			skipOnWin: false,
		},
		{
			name:      "detect mixed-case fish",
			shellEnv:  "/usr/local/bin/Fish",
			want:      Fish,
			wantErr:   false,
			skipOnWin: false,
		},
		{
			name:      "detect pwsh with exe suffix",
			shellEnv:  "/usr/bin/pwsh.exe",
			want:      Powershell,
			wantErr:   false,
			skipOnWin: false,
		},
		{
			name:      "unsupported shell",
			shellEnv:  "/bin/tcsh",
			want:      "",
			wantErr:   true,
			skipOnWin: true,
		},
		{
			name:      "empty shell env on non-windows",
			shellEnv:  "",
			want:      "",
			wantErr:   true,
			skipOnWin: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skipOnWin && runtime.GOOS == "windows" {
				t.Skip("Skipping test on Windows")
			}

			if tt.shellEnv != "" {
				os.Setenv("SHELL", tt.shellEnv)
			} else {
				os.Unsetenv("SHELL")
			}

			got, err := DetectShell()
			if (err != nil) != tt.wantErr {
				t.Errorf("DetectShell() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("DetectShell() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetInstallPath(t *testing.T) {
	tmpDir := t.TempDir()

	tests := []struct {
		name        string
		shell       Shell
		wantContain string
		wantErr     bool
	}{
		{
			name:        "bash completion path contains pics",
			shell:       Bash,
			wantContain: "pics",
			wantErr:     false,
		},
		{
			name:        "zsh completion path",
			shell:       Zsh,
			wantContain: "_pics",
			wantErr:     false,
		},
		{
			name:        "fish completion path",
			shell:       Fish,
			wantContain: "pics.fish",
			wantErr:     false,
		},
		{
			name:        "unsupported shell",
			shell:       Shell("tcsh"),
			wantContain: "",
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetInstallPath(tt.shell, tmpDir)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetInstallPath() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				if !strings.Contains(got, tt.wantContain) {
					t.Errorf("GetInstallPath() = %v, want to contain %v", got, tt.wantContain)
				}
				// Verify path starts with provided home directory
				if !strings.HasPrefix(got, tmpDir) {
					t.Errorf("GetInstallPath() = %v, expected path to start with %v", got, tmpDir)
				}
			}
		})
	}
}

func TestGetInstallPath_Zsh(t *testing.T) {
	tmpDir := t.TempDir()

	path, err := GetInstallPath(Zsh, tmpDir)
	if err != nil {
		t.Fatalf("GetInstallPath(Zsh) error = %v", err)
	}

	if !strings.Contains(path, ".zsh/completion/_pics") {
		t.Errorf("GetInstallPath(Zsh) = %v, want to contain .zsh/completion/_pics", path)
	}
}

func TestGetInstallPath_Fish(t *testing.T) {
	tmpDir := t.TempDir()

	path, err := GetInstallPath(Fish, tmpDir)
	if err != nil {
		t.Fatalf("GetInstallPath(Fish) error = %v", err)
	}

	if !strings.Contains(path, ".config/fish/completions/pics.fish") {
		t.Errorf("GetInstallPath(Fish) = %v, want to contain .config/fish/completions/pics.fish", path)
	}
}

func TestNormaliseShell(t *testing.T) {
	tests := []struct {
		input string
		want  Shell
	}{
		{"bash", Bash},
		{"BASH", Bash},
		{"  Zsh  ", Zsh},
		{"Fish.EXE", Fish},
		{"PowerShell.exe", Powershell},
		{"pwsh", Powershell},
		{"pwsh.exe", Powershell},
		{"  PWSH.EXE  ", Powershell},
	}

	for _, tt := range tests {
		if got := normaliseShell(tt.input); got != tt.want {
			t.Errorf("normaliseShell(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestQuoteBashPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "standard path",
			path: "/home/user/.bash_completion.d/pics",
			want: "'/home/user/.bash_completion.d/pics'",
		},
		{
			name: "path with spaces",
			path: "/home/jane doe/.bash_completion.d/pics",
			want: "'/home/jane doe/.bash_completion.d/pics'",
		},
		{
			name: "path with single quote",
			path: "/home/o'brien/.bash_completion.d/pics",
			want: `'/home/o'\''brien/.bash_completion.d/pics'`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := quoteBashPath(tt.path); got != tt.want {
				t.Errorf("quoteBashPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsBashSourceLine(t *testing.T) {
	installPath := "/home/jane doe/.bash_completion.d/pics"
	quotePath := "/home/o'brien/.bash_completion.d/pics"

	tests := []struct {
		name        string
		line        string
		installPath string
		want        bool
	}{
		{
			name:        "single-quoted source line",
			line:        "source '/home/jane doe/.bash_completion.d/pics'",
			installPath: installPath,
			want:        true,
		},
		{
			name:        "double-quoted source line",
			line:        `source "/home/jane doe/.bash_completion.d/pics"`,
			installPath: installPath,
			want:        true,
		},
		{
			name:        "legacy unquoted source line",
			line:        "source /home/user/.bash_completion.d/pics",
			installPath: "/home/user/.bash_completion.d/pics",
			want:        true,
		},
		{
			name:        "dot builtin single-quoted",
			line:        ". '/home/jane doe/.bash_completion.d/pics'",
			installPath: installPath,
			want:        true,
		},
		{
			name:        "dot builtin with leading spaces and tab",
			line:        "  .\t'/home/jane doe/.bash_completion.d/pics'  ",
			installPath: installPath,
			want:        true,
		},
		{
			name:        "escaped single quote in path",
			line:        `source '/home/o'\''brien/.bash_completion.d/pics'`,
			installPath: quotePath,
			want:        true,
		},
		{
			name:        "commented source line ignored",
			line:        "# source '/home/jane doe/.bash_completion.d/pics'",
			installPath: installPath,
			want:        false,
		},
		{
			name:        "prefix matching path ignored",
			line:        "source '/home/jane doe/.bash_completion.d/pics-extra'",
			installPath: installPath,
			want:        false,
		},
		{
			name:        "unquoted prefix matching path ignored",
			line:        "source /home/user/.bash_completion.d/pics-extra",
			installPath: "/home/user/.bash_completion.d/pics",
			want:        false,
		},
		{
			name:        "unrelated command containing path ignored",
			line:        "echo '/home/jane doe/.bash_completion.d/pics'",
			installPath: installPath,
			want:        false,
		},
		{
			name:        "source prefix identifier ignored",
			line:        "source_helper '/home/jane doe/.bash_completion.d/pics'",
			installPath: installPath,
			want:        false,
		},
		{
			name:        "dot without space ignored",
			line:        "./home/user/.bash_completion.d/pics",
			installPath: "/home/user/.bash_completion.d/pics",
			want:        false,
		},
		{
			name:        "compound command ignored",
			line:        "source '/home/jane doe/.bash_completion.d/pics' && echo loaded",
			installPath: installPath,
			want:        false,
		},
		{
			name:        "empty line ignored",
			line:        "   ",
			installPath: installPath,
			want:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBashSourceLine(tt.line, tt.installPath); got != tt.want {
				t.Errorf("isBashSourceLine(%q, %q) = %v, want %v", tt.line, tt.installPath, got, tt.want)
			}
		})
	}
}
