package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/acm19/pics/apps/cli/completion"
	"github.com/acm19/pics/internal/logger"
	"github.com/acm19/pics/internal/pics"
	"github.com/barasher/go-exiftool"
	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags.
var version = "dev"

var rootCmd = &cobra.Command{
	Use:          "pics",
	Short:        "A Go application for organising and compressing photos and videos",
	Long:         `Pics helps you organise media files, compress images, and backup/restore to S3.`,
	Version:      version,
	SilenceUsage: true,
}

var parseCmd = &cobra.Command{
	Use:   "parse SOURCE_DIR TARGET_DIR",
	Short: "Process and organise media files",
	Long:  `Copies media files from source subdirectories, optionally compresses JPEGs, organises into date-based directories, and separates regular videos and iPhone live videos.`,
	Args:  cobra.ExactArgs(2),
	RunE:  runParse,
}

var renameCmd = &cobra.Command{
	Use:   "rename DIRECTORY NAME",
	Short: "Rename a date-based directory and its media",
	Long:  `Renames a date-based directory (format: YYYY MM Month DD [current-name]) and updates all image, live video, and video filenames.`,
	Args:  cobra.ExactArgs(2),
	RunE:  runRename,
}

var backupCmd = &cobra.Command{
	Use:   "backup SOURCE_DIR BUCKET",
	Short: "Backup directories to S3",
	Long:  `Creates tar.gz archives of each subdirectory and uploads to S3 with deduplication (MD5 hash comparison).`,
	Args:  cobra.ExactArgs(2),
	RunE:  runBackup,
}

var thawCmd = &cobra.Command{
	Use:   "thaw BUCKET",
	Short: "Initiate Glacier / Deep Archive thaw for S3 backups",
	Long:  `Initiates S3 Glacier / Deep Archive restore requests for archived backup objects so they can be downloaded with 'pics restore'.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runThaw,
}

var restoreCmd = &cobra.Command{
	Use:   "restore BUCKET TARGET_DIR",
	Short: "Restore directories from S3",
	Long:  `Downloads and extracts backup archives from S3 with optional date-range filtering. Archived Glacier / Deep Archive objects must be thawed first using 'pics thaw'.`,
	Args:  cobra.ExactArgs(2),
	RunE:  runRestore,
}

var (
	parseFlags struct {
		compressJPEGs bool
		jpegQuality   int
		tempDir       string
	}
	backupFlags struct {
		maxConcurrent int
	}
	thawFlags struct {
		maxConcurrent int
		fromFilter    string
		toFilter      string
		tier          string
		restoreDays   int
	}
	restoreFlags struct {
		maxConcurrent int
		fromFilter    string
		toFilter      string
	}
)

func init() {
	// Parse command flags
	defaultParse := pics.DefaultParseOptions()
	parseCmd.Flags().BoolVarP(&parseFlags.compressJPEGs, "compress", "c", defaultParse.CompressJPEGs, "Enable JPEG compression")
	parseCmd.Flags().IntVarP(&parseFlags.jpegQuality, "rate", "r", defaultParse.JPEGQuality, "JPEG compression quality (1-100)")
	parseCmd.Flags().StringVar(&parseFlags.tempDir, "temp-dir", defaultParse.TempDir, "Parent directory for temporary staging files (default: sibling of TARGET_DIR)")

	// Backup command flags
	backupCmd.Flags().IntVarP(&backupFlags.maxConcurrent, "max-concurrent", "c", 5, "Maximum concurrent operations")

	// Thaw command flags
	defaultThaw := pics.DefaultThawOptions()
	thawCmd.Flags().IntVarP(&thawFlags.maxConcurrent, "max-concurrent", "c", defaultThaw.MaxConcurrency, "Maximum concurrent operations")
	thawCmd.Flags().StringVar(&thawFlags.fromFilter, "from", "", "Lower bound in format YYYY or MM/YYYY")
	thawCmd.Flags().StringVar(&thawFlags.toFilter, "to", "", "Upper bound in format YYYY or MM/YYYY")
	thawCmd.Flags().StringVar(&thawFlags.tier, "tier", string(defaultThaw.Tier), "Glacier retrieval tier (Bulk, Standard, or Expedited)")
	thawCmd.Flags().IntVar(&thawFlags.restoreDays, "restore-days", defaultThaw.RestoreDays, "Number of days thawed objects remain downloadable")

	// Restore command flags
	restoreCmd.Flags().IntVarP(&restoreFlags.maxConcurrent, "max-concurrent", "c", 5, "Maximum concurrent operations")
	restoreCmd.Flags().StringVar(&restoreFlags.fromFilter, "from", "", "Lower bound in format YYYY or MM/YYYY")
	restoreCmd.Flags().StringVar(&restoreFlags.toFilter, "to", "", "Upper bound in format YYYY or MM/YYYY")

	// Add all subcommands
	rootCmd.AddCommand(parseCmd, renameCmd, backupCmd, thawCmd, restoreCmd)

	// Add autocomplete commands
	rootCmd.AddCommand(completion.NewInstallCmd(rootCmd))
	rootCmd.AddCommand(completion.NewUninstallCmd())
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func runParse(cmd *cobra.Command, args []string) error {
	sourceDir := args[0]
	targetDir := args[1]

	if parseFlags.compressJPEGs && (parseFlags.jpegQuality < 1 || parseFlags.jpegQuality > 100) {
		return fmt.Errorf("invalid --rate value %d: must be between 1 and 100 when --compress is enabled", parseFlags.jpegQuality)
	}

	fileStats := pics.NewFileStats()
	if err := fileStats.ValidateDirectories(sourceDir, targetDir); err != nil {
		return fmt.Errorf("directory validation failed: %w", err)
	}

	if cmd != nil && cmd.Flags().Changed("temp-dir") && strings.TrimSpace(parseFlags.tempDir) == "" {
		return fmt.Errorf("invalid --temp-dir: must not be blank")
	}
	if err := pics.ValidateTempDir(sourceDir, parseFlags.tempDir); err != nil {
		return fmt.Errorf("invalid --temp-dir: %w", err)
	}

	sourceCount, err := fileStats.GetFileCount(sourceDir)
	if err != nil {
		return fmt.Errorf("error counting source files: %w", err)
	}

	initialTargetCount, err := fileStats.GetFileCount(targetDir)
	if err != nil {
		return fmt.Errorf("error counting initial target files: %w", err)
	}

	// Initialise exiftool after validating flags and directories
	et, err := exiftool.NewExiftool()
	if err != nil {
		return fmt.Errorf("failed to initialise exiftool: %w", err)
	}
	defer et.Close()

	opts := pics.DefaultParseOptions()
	opts.CompressJPEGs = parseFlags.compressJPEGs
	opts.JPEGQuality = parseFlags.jpegQuality
	opts.TempDir = strings.TrimSpace(parseFlags.tempDir)

	logger.Info("Starting media parsing", "source", sourceDir, "target", targetDir)
	organiser := pics.NewFileOrganiser(et)
	exifWriter := pics.NewExifWriter(et)
	parser := pics.NewMediaParser("", organiser, exifWriter)
	if err := parser.Parse(sourceDir, targetDir, opts); err != nil {
		return fmt.Errorf("parse failed: %w", err)
	}

	targetCount, err := fileStats.GetFileCount(targetDir)
	if err != nil {
		return fmt.Errorf("error counting target files: %w", err)
	}

	addedCount := targetCount - initialTargetCount
	if sourceCount != addedCount {
		return fmt.Errorf("file count mismatch: source_files=%d added_target_files=%d difference=%d", sourceCount, addedCount, addedCount-sourceCount)
	}

	logger.Info("Processing completed successfully", "files_processed", sourceCount, "verification", "source and target file counts match")
	return nil
}

func runRename(cmd *cobra.Command, args []string) error {
	directory := args[0]
	newName := args[1]

	// Validate directory before initialising exiftool
	info, err := os.Stat(directory)
	if err != nil {
		return fmt.Errorf("directory does not exist: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path is not a directory: %s", directory)
	}

	// Initialise exiftool for this command
	et, err := exiftool.NewExiftool()
	if err != nil {
		return fmt.Errorf("failed to initialise exiftool: %w", err)
	}
	defer et.Close()

	renamer := pics.NewDirectoryRenamer(et)
	if err := renamer.RenameDirectory(directory, newName); err != nil {
		return fmt.Errorf("rename failed: %w", err)
	}

	logger.Info("Rename completed successfully")
	return nil
}

func runBackup(cmd *cobra.Command, args []string) error {
	sourceDir := args[0]
	bucket := args[1]

	if backupFlags.maxConcurrent < 1 {
		return fmt.Errorf("invalid --max-concurrent value %d: must be at least 1", backupFlags.maxConcurrent)
	}

	// Validate source directory exists
	if info, err := os.Stat(sourceDir); err != nil {
		return fmt.Errorf("source directory does not exist: %w", err)
	} else if !info.IsDir() {
		return fmt.Errorf("source path is not a directory: %s", sourceDir)
	}

	// Create cancellable context for graceful shutdown on SIGINT/SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	backup, err := pics.NewS3Backup(ctx)
	if err != nil {
		return fmt.Errorf("failed to initialise backup: %w", err)
	}

	logger.Info("Starting backup", "source", sourceDir, "bucket", bucket, "max_concurrent", backupFlags.maxConcurrent)
	if err := backup.BackupDirectories(ctx, sourceDir, bucket, backupFlags.maxConcurrent, nil); err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}

	logger.Info("Backup completed successfully")
	return nil
}

func runThaw(cmd *cobra.Command, args []string) error {
	bucket := args[0]

	if thawFlags.maxConcurrent < 1 {
		return fmt.Errorf("invalid --max-concurrent value %d: must be at least 1", thawFlags.maxConcurrent)
	}

	if thawFlags.restoreDays < 1 {
		return fmt.Errorf("invalid --restore-days value %d: must be at least 1", thawFlags.restoreDays)
	}

	filter, err := parseRestoreFilter(thawFlags.fromFilter, thawFlags.toFilter)
	if err != nil {
		return fmt.Errorf("invalid date filter: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	backup, err := pics.NewS3Backup(ctx)
	if err != nil {
		return fmt.Errorf("failed to initialise backup: %w", err)
	}

	opts := pics.DefaultThawOptions()
	opts.Filter = filter
	opts.Tier = pics.ThawTier(thawFlags.tier)
	opts.RestoreDays = thawFlags.restoreDays
	opts.MaxConcurrency = thawFlags.maxConcurrent

	logger.Info("Starting Glacier thaw", "bucket", bucket, "tier", opts.Tier, "restore_days", opts.RestoreDays, "max_concurrent", opts.MaxConcurrency, "filter", filter)
	if err := backup.ThawDirectories(ctx, bucket, opts, nil); err != nil {
		return fmt.Errorf("thaw failed: %w", err)
	}

	logger.Info("Thaw request completed successfully")
	return nil
}

func runRestore(cmd *cobra.Command, args []string) error {
	bucket := args[0]
	targetDir := args[1]

	if restoreFlags.maxConcurrent < 1 {
		return fmt.Errorf("invalid --max-concurrent value %d: must be at least 1", restoreFlags.maxConcurrent)
	}

	filter, err := parseRestoreFilter(restoreFlags.fromFilter, restoreFlags.toFilter)
	if err != nil {
		return fmt.Errorf("invalid date filter: %w", err)
	}

	// Validate target directory exists
	if info, err := os.Stat(targetDir); err != nil {
		return fmt.Errorf("target directory does not exist: %w", err)
	} else if !info.IsDir() {
		return fmt.Errorf("target path is not a directory: %s", targetDir)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	backup, err := pics.NewS3Backup(ctx)
	if err != nil {
		return fmt.Errorf("failed to initialise backup: %w", err)
	}

	logger.Info("Starting restore", "bucket", bucket, "target", targetDir, "max_concurrent", restoreFlags.maxConcurrent, "filter", filter)
	if err := backup.RestoreDirectories(ctx, bucket, targetDir, filter, restoreFlags.maxConcurrent, nil); err != nil {
		return fmt.Errorf("restore failed: %w", err)
	}

	logger.Info("Restore completed successfully")
	return nil
}

// parseRestoreFilter parses optional --from and --to date range flags.
func parseRestoreFilter(from, to string) (pics.RestoreFilter, error) {
	var filter pics.RestoreFilter

	if from != "" {
		year, month, err := parseYearMonth(from)
		if err != nil {
			return filter, fmt.Errorf("invalid FROM value %q (expected YYYY or MM/YYYY): %w", from, err)
		}
		filter.FromYear = year
		filter.FromMonth = month
	}

	if to != "" {
		year, month, err := parseYearMonth(to)
		if err != nil {
			return filter, fmt.Errorf("invalid TO value %q (expected YYYY or MM/YYYY): %w", to, err)
		}
		filter.ToYear = year
		filter.ToMonth = month
	}

	// Reject inverted ranges when both bounds are set, treating year-only
	// bounds as January (from) through December (to).
	if filter.FromYear > 0 && filter.ToYear > 0 {
		fromMonth := filter.FromMonth
		if fromMonth == 0 {
			fromMonth = 1
		}
		toMonth := filter.ToMonth
		if toMonth == 0 {
			toMonth = 12
		}
		if filter.FromYear > filter.ToYear || (filter.FromYear == filter.ToYear && fromMonth > toMonth) {
			return filter, fmt.Errorf("invalid date range: --from (%s) must be less than or equal to --to (%s)", from, to)
		}
	}

	return filter, nil
}

// parseYearMonth parses a date string in format "YYYY" or "MM/YYYY".
// Returns (year, month, error). Month is 0 if not specified.
func parseYearMonth(s string) (int, int, error) {
	parts := strings.Split(s, "/")

	if len(parts) == 1 {
		// Format: YYYY
		year, err := strconv.Atoi(parts[0])
		if err != nil || year < 1000 || year > 9999 {
			return 0, 0, fmt.Errorf("invalid year: %s", parts[0])
		}
		return year, 0, nil
	} else if len(parts) == 2 {
		// Format: MM/YYYY
		month, err := strconv.Atoi(parts[0])
		if err != nil || month < 1 || month > 12 {
			return 0, 0, fmt.Errorf("invalid month (must be 1-12): %s", parts[0])
		}
		year, err := strconv.Atoi(parts[1])
		if err != nil || year < 1000 || year > 9999 {
			return 0, 0, fmt.Errorf("invalid year: %s", parts[1])
		}
		return year, month, nil
	}

	return 0, 0, fmt.Errorf("invalid format (expected YYYY or MM/YYYY): %s", s)
}
