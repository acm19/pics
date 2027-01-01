package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acm19/pics/internal/pics"
	"github.com/spf13/cobra"
)

func TestParseYearMonth(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		expectedYear  int
		expectedMonth int
		expectError   bool
	}{
		{
			name:          "valid year only",
			input:         "2023",
			expectedYear:  2023,
			expectedMonth: 0,
			expectError:   false,
		},
		{
			name:          "valid year and month",
			input:         "06/2023",
			expectedYear:  2023,
			expectedMonth: 6,
			expectError:   false,
		},
		{
			name:          "valid month 12",
			input:         "12/2023",
			expectedYear:  2023,
			expectedMonth: 12,
			expectError:   false,
		},
		{
			name:          "valid month 1",
			input:         "01/2024",
			expectedYear:  2024,
			expectedMonth: 1,
			expectError:   false,
		},
		{
			name:        "invalid year too short",
			input:       "23",
			expectError: true,
		},
		{
			name:        "invalid year too long",
			input:       "20234",
			expectError: true,
		},
		{
			name:        "invalid month 0",
			input:       "00/2023",
			expectError: true,
		},
		{
			name:        "invalid month 13",
			input:       "13/2023",
			expectError: true,
		},
		{
			name:        "invalid month negative",
			input:       "-1/2023",
			expectError: true,
		},
		{
			name:        "invalid format too many parts",
			input:       "06/15/2023",
			expectError: true,
		},
		{
			name:        "invalid format non-numeric year",
			input:       "abc",
			expectError: true,
		},
		{
			name:        "invalid format non-numeric month",
			input:       "abc/2023",
			expectError: true,
		},
		{
			name:        "empty string",
			input:       "",
			expectError: true,
		},
		{
			name:          "year at lower bound",
			input:         "1000",
			expectedYear:  1000,
			expectedMonth: 0,
			expectError:   false,
		},
		{
			name:          "year at upper bound",
			input:         "9999",
			expectedYear:  9999,
			expectedMonth: 0,
			expectError:   false,
		},
		{
			name:        "year below lower bound",
			input:       "999",
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			year, month, err := parseYearMonth(tt.input)

			if tt.expectError {
				if err == nil {
					t.Errorf("Expected error for input %q, got nil", tt.input)
				}
				return
			}

			if err != nil {
				t.Errorf("Expected no error for input %q, got: %v", tt.input, err)
				return
			}

			if year != tt.expectedYear {
				t.Errorf("Expected year %d, got %d", tt.expectedYear, year)
			}

			if month != tt.expectedMonth {
				t.Errorf("Expected month %d, got %d", tt.expectedMonth, month)
			}
		})
	}
}

func TestParseRestoreFilter(t *testing.T) {
	tests := []struct {
		name      string
		from      string
		to        string
		wantFromY int
		wantFromM int
		wantToY   int
		wantToM   int
		wantErr   bool
	}{
		{
			name:      "valid month/year to year",
			from:      "08/2024",
			to:        "2025",
			wantFromY: 2024,
			wantFromM: 8,
			wantToY:   2025,
			wantToM:   0,
		},
		{
			name:      "equal month/year bounds",
			from:      "08/2024",
			to:        "08/2024",
			wantFromY: 2024,
			wantFromM: 8,
			wantToY:   2024,
			wantToM:   8,
		},
		{
			name:      "equal year-only bounds",
			from:      "2024",
			to:        "2024",
			wantFromY: 2024,
			wantFromM: 0,
			wantToY:   2024,
			wantToM:   0,
		},
		{
			name:      "year-only from to early month in same year",
			from:      "2024",
			to:        "03/2024",
			wantFromY: 2024,
			wantFromM: 0,
			wantToY:   2024,
			wantToM:   3,
		},
		{
			name:      "late month from to year-only in same year",
			from:      "11/2024",
			to:        "2024",
			wantFromY: 2024,
			wantFromM: 11,
			wantToY:   2024,
			wantToM:   0,
		},
		{
			name:    "invalid from value",
			from:    "bad",
			to:      "",
			wantErr: true,
		},
		{
			name:    "invalid to value",
			from:    "",
			to:      "13/2025",
			wantErr: true,
		},
		{
			name:    "inverted year range",
			from:    "2025",
			to:      "2024",
			wantErr: true,
		},
		{
			name:    "inverted month range within same year",
			from:    "09/2024",
			to:      "04/2024",
			wantErr: true,
		},
		{
			name:    "inverted boundary across years",
			from:    "01/2025",
			to:      "12/2024",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter, err := parseRestoreFilter(tt.from, tt.to)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseRestoreFilter(%q, %q) expected error, got nil", tt.from, tt.to)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseRestoreFilter(%q, %q) unexpected error: %v", tt.from, tt.to, err)
			}
			if filter.FromYear != tt.wantFromY || filter.FromMonth != tt.wantFromM ||
				filter.ToYear != tt.wantToY || filter.ToMonth != tt.wantToM {
				t.Errorf("unexpected filter: got %+v, want {%d %d %d %d}",
					filter, tt.wantFromY, tt.wantFromM, tt.wantToY, tt.wantToM)
			}
		})
	}
}

func TestSubcommandsUseRunE(t *testing.T) {
	cmds := []*cobra.Command{parseCmd, renameCmd, backupCmd, thawCmd, restoreCmd}
	for _, cmd := range cmds {
		if cmd.RunE == nil {
			t.Errorf("command %q should use RunE", cmd.Name())
		}
		if cmd.Run != nil {
			t.Errorf("command %q should not set Run when using RunE", cmd.Name())
		}
	}
}

func TestRunParseValidation(t *testing.T) {
	origFlags := parseFlags
	t.Cleanup(func() { parseFlags = origFlags })

	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// Disable PATH so any premature exiftool initialisation would fail differently.
	t.Setenv("PATH", "")

	t.Run("rate below 1 rejected when compress is enabled", func(t *testing.T) {
		parseFlags.compressJPEGs = true
		parseFlags.jpegQuality = 0
		err := runParse(parseCmd, []string{srcDir, dstDir})
		if err == nil || !strings.Contains(err.Error(), "--rate") {
			t.Errorf("expected --rate validation error, got: %v", err)
		}
	})

	t.Run("rate above 100 rejected when compress is enabled", func(t *testing.T) {
		parseFlags.compressJPEGs = true
		parseFlags.jpegQuality = 101
		err := runParse(parseCmd, []string{srcDir, dstDir})
		if err == nil || !strings.Contains(err.Error(), "--rate") {
			t.Errorf("expected --rate validation error, got: %v", err)
		}
	})

	t.Run("non-existent source directory rejected before exiftool", func(t *testing.T) {
		parseFlags.compressJPEGs = false
		parseFlags.jpegQuality = 0
		parseFlags.tempDir = ""
		err := runParse(parseCmd, []string{filepath.Join(srcDir, "missing"), dstDir})
		if err == nil || !strings.Contains(err.Error(), "directory validation failed") {
			t.Errorf("expected directory validation error, got: %v", err)
		}
	})

	t.Run("invalid --temp-dir rejected before exiftool", func(t *testing.T) {
		t.Cleanup(func() {
			parseFlags.tempDir = ""
			if f := parseCmd.Flags().Lookup("temp-dir"); f != nil {
				f.Changed = false
			}
		})

		parseFlags.compressJPEGs = false
		parseFlags.jpegQuality = 50

		nestedInSrc := filepath.Join(srcDir, "nested")
		if err := os.MkdirAll(nestedInSrc, 0755); err != nil {
			t.Fatalf("failed to create nested source dir: %v", err)
		}
		regularFile := filepath.Join(t.TempDir(), "not_a_dir")
		if err := os.WriteFile(regularFile, []byte("x"), 0644); err != nil {
			t.Fatalf("failed to create regular file: %v", err)
		}

		for _, tc := range []struct {
			name    string
			val     string
			changed bool
		}{
			{name: "missing path", val: filepath.Join(srcDir, "no-such-temp")},
			{name: "regular file", val: regularFile},
			{name: "equal to sourceDir", val: srcDir},
			{name: "nested inside sourceDir", val: nestedInSrc},
			{name: "whitespace only", val: "   "},
			{name: "explicitly blank flag", val: "", changed: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				parseFlags.tempDir = tc.val
				if f := parseCmd.Flags().Lookup("temp-dir"); f != nil {
					f.Changed = tc.changed
				}
				err := runParse(parseCmd, []string{srcDir, dstDir})
				if err == nil || !strings.Contains(err.Error(), "--temp-dir") {
					t.Errorf("expected --temp-dir validation error for %s, got: %v", tc.name, err)
				}
			})
		}
	})

	t.Run("parse command exposes --temp-dir flag", func(t *testing.T) {
		flag := parseCmd.Flags().Lookup("temp-dir")
		if flag == nil {
			t.Fatal("expected parse command to register --temp-dir flag")
		}
		if flag.DefValue != "" {
			t.Errorf("expected --temp-dir default to be empty, got %q", flag.DefValue)
		}
	})
}

func TestRunParseIncrementalFileCount(t *testing.T) {
	origFlags := parseFlags
	t.Cleanup(func() { parseFlags = origFlags })

	parseFlags.compressJPEGs = false
	parseFlags.jpegQuality = 50
	parseFlags.tempDir = ""

	t.Run("empty source with pre-existing target files", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()

		existingDir := filepath.Join(dstDir, "2024 01 January 01")
		if err := os.MkdirAll(existingDir, 0755); err != nil {
			t.Fatalf("failed to create existing target dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(existingDir, "2024_01_January_01_0001.jpg"), []byte("existing"), 0644); err != nil {
			t.Fatalf("failed to write existing file: %v", err)
		}

		if err := runParse(parseCmd, []string{srcDir, dstDir}); err != nil {
			t.Fatalf("expected incremental parse with pre-existing target files to succeed, got: %v", err)
		}
	})

	t.Run("valid --temp-dir override succeeds", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		customTmp := t.TempDir()
		parseFlags.tempDir = customTmp
		t.Cleanup(func() { parseFlags.tempDir = "" })

		if err := runParse(parseCmd, []string{srcDir, dstDir}); err != nil {
			t.Fatalf("expected parse with valid --temp-dir to succeed, got: %v", err)
		}
	})

	t.Run("new source file added alongside pre-existing target files", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()

		existingDir := filepath.Join(dstDir, "2024 01 January 01")
		if err := os.MkdirAll(existingDir, 0755); err != nil {
			t.Fatalf("failed to create existing target dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(existingDir, "2024_01_January_01_00001.jpg"), []byte("existing"), 0644); err != nil {
			t.Fatalf("failed to write existing file: %v", err)
		}

		// Create a non-empty media file in srcDir so addedCount > 0 is verified.
		newPhoto := filepath.Join(srcDir, "new_photo.jpg")
		if err := os.WriteFile(newPhoto, []byte("new-photo-bytes"), 0644); err != nil {
			t.Fatalf("failed to write new source file: %v", err)
		}

		if err := runParse(parseCmd, []string{srcDir, dstDir}); err != nil {
			t.Fatalf("expected incremental parse adding a new file to succeed, got: %v", err)
		}

		stats := pics.NewFileStats()
		finalCount, err := stats.GetFileCount(dstDir)
		if err != nil {
			t.Fatalf("failed to count target files: %v", err)
		}
		if finalCount != 2 {
			t.Errorf("expected 2 total files in target directory (1 existing + 1 added), got %d", finalCount)
		}
	})
}

func TestRunRenameValidation(t *testing.T) {
	// Disable PATH to confirm validation runs before exiftool initialisation.
	t.Setenv("PATH", "")

	t.Run("missing directory", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		err := runRename(renameCmd, []string{missing, "Holiday"})
		if err == nil || !strings.Contains(err.Error(), "directory does not exist") {
			t.Errorf("expected directory existence error, got: %v", err)
		}
	})

	t.Run("file instead of directory", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "file.txt")
		if err := os.WriteFile(filePath, []byte("hello"), 0644); err != nil {
			t.Fatalf("failed to create file: %v", err)
		}
		err := runRename(renameCmd, []string{filePath, "Holiday"})
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("expected not a directory error, got: %v", err)
		}
	})
}

func TestRunBackupValidation(t *testing.T) {
	origFlags := backupFlags
	t.Cleanup(func() { backupFlags = origFlags })

	t.Run("invalid max-concurrent", func(t *testing.T) {
		backupFlags.maxConcurrent = 0
		err := runBackup(backupCmd, []string{t.TempDir(), "my-bucket"})
		if err == nil || !strings.Contains(err.Error(), "--max-concurrent") {
			t.Errorf("expected --max-concurrent error, got: %v", err)
		}
	})

	t.Run("missing source directory", func(t *testing.T) {
		backupFlags.maxConcurrent = 2
		err := runBackup(backupCmd, []string{filepath.Join(t.TempDir(), "missing"), "my-bucket"})
		if err == nil || !strings.Contains(err.Error(), "source directory does not exist") {
			t.Errorf("expected source directory error, got: %v", err)
		}
	})

	t.Run("source path is file", func(t *testing.T) {
		backupFlags.maxConcurrent = 2
		filePath := filepath.Join(t.TempDir(), "file.txt")
		if err := os.WriteFile(filePath, []byte("x"), 0644); err != nil {
			t.Fatalf("failed to create file: %v", err)
		}
		err := runBackup(backupCmd, []string{filePath, "my-bucket"})
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("expected not a directory error, got: %v", err)
		}
	})
}

func TestRunThawValidation(t *testing.T) {
	origFlags := thawFlags
	t.Cleanup(func() { thawFlags = origFlags })

	t.Run("invalid max-concurrent", func(t *testing.T) {
		thawFlags.maxConcurrent = 0
		thawFlags.restoreDays = 7
		thawFlags.fromFilter = ""
		thawFlags.toFilter = ""
		err := runThaw(thawCmd, []string{"my-bucket"})
		if err == nil || !strings.Contains(err.Error(), "--max-concurrent") {
			t.Errorf("expected --max-concurrent error, got: %v", err)
		}
	})

	t.Run("invalid restore-days", func(t *testing.T) {
		thawFlags.maxConcurrent = 2
		thawFlags.restoreDays = 0
		thawFlags.fromFilter = ""
		thawFlags.toFilter = ""
		err := runThaw(thawCmd, []string{"my-bucket"})
		if err == nil || !strings.Contains(err.Error(), "--restore-days") {
			t.Errorf("expected --restore-days error, got: %v", err)
		}
	})

	t.Run("inverted date range", func(t *testing.T) {
		thawFlags.maxConcurrent = 2
		thawFlags.restoreDays = 7
		thawFlags.fromFilter = "2025"
		thawFlags.toFilter = "2024"
		err := runThaw(thawCmd, []string{"my-bucket"})
		if err == nil || !strings.Contains(err.Error(), "invalid date range") {
			t.Errorf("expected invalid date range error, got: %v", err)
		}
	})
}

func TestRunRestoreValidation(t *testing.T) {
	origFlags := restoreFlags
	t.Cleanup(func() { restoreFlags = origFlags })

	t.Run("invalid max-concurrent", func(t *testing.T) {
		restoreFlags.maxConcurrent = -1
		restoreFlags.fromFilter = ""
		restoreFlags.toFilter = ""
		err := runRestore(restoreCmd, []string{"my-bucket", t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "--max-concurrent") {
			t.Errorf("expected --max-concurrent error, got: %v", err)
		}
	})

	t.Run("inverted date range", func(t *testing.T) {
		restoreFlags.maxConcurrent = 2
		restoreFlags.fromFilter = "10/2024"
		restoreFlags.toFilter = "05/2024"
		err := runRestore(restoreCmd, []string{"my-bucket", t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "invalid date range") {
			t.Errorf("expected invalid date range error, got: %v", err)
		}
	})

	t.Run("missing target directory", func(t *testing.T) {
		restoreFlags.maxConcurrent = 2
		restoreFlags.fromFilter = ""
		restoreFlags.toFilter = ""
		err := runRestore(restoreCmd, []string{"my-bucket", filepath.Join(t.TempDir(), "missing")})
		if err == nil || !strings.Contains(err.Error(), "target directory does not exist") {
			t.Errorf("expected target directory error, got: %v", err)
		}
	})

	t.Run("target path is file", func(t *testing.T) {
		restoreFlags.maxConcurrent = 2
		restoreFlags.fromFilter = ""
		restoreFlags.toFilter = ""
		filePath := filepath.Join(t.TempDir(), "file.txt")
		if err := os.WriteFile(filePath, []byte("x"), 0644); err != nil {
			t.Fatalf("failed to create file: %v", err)
		}
		err := runRestore(restoreCmd, []string{"my-bucket", filePath})
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("expected not a directory error, got: %v", err)
		}
	})
}
