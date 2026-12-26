package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/acm19/pics/apps/cli/completion"
	"github.com/acm19/pics/internal/logger"
	"github.com/acm19/pics/internal/pics"
	"github.com/barasher/go-exiftool"
	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags.
var version = "dev"

var rootCmd = &cobra.Command{
	Use:     "pics",
	Short:   "A Go application for organising and compressing photos and videos",
	Long:    `Pics helps you organise media files, compress images, and backup/restore to S3.`,
	Version: version,
}

var parseCmd = &cobra.Command{
	Use:   "parse SOURCE_DIR TARGET_DIR",
	Short: "Process and organise media files",
	Long:  `Copies media files from source subdirectories, optionally compresses JPEGs, organises into date-based directories, and separates regular videos and iPhone live videos.`,
	Args:  cobra.ExactArgs(2),
	Run:   runParse,
}

var renameCmd = &cobra.Command{
	Use:   "rename DIRECTORY NAME",
	Short: "Rename a date-based directory and its media",
	Long:  `Renames a date-based directory (format: YYYY MM Month DD [current-name]) and updates all image, live video, and video filenames.`,
	Args:  cobra.ExactArgs(2),
	Run:   runRename,
}

var backupCmd = &cobra.Command{
	Use:   "backup SOURCE_DIR BUCKET",
	Short: "Backup directories to S3",
	Long:  `Creates tar.gz archives of each subdirectory and uploads to S3 with deduplication (MD5 hash comparison).`,
	Args:  cobra.ExactArgs(2),
	Run:   runBackup,
}

var thawCmd = &cobra.Command{
	Use:   "thaw BUCKET",
	Short: "Initiate Glacier / Deep Archive thaw for S3 backups",
	Long:  `Initiates S3 Glacier / Deep Archive restore requests for archived backup objects so they can be downloaded with 'pics restore'.`,
	Args:  cobra.ExactArgs(1),
	Run:   runThaw,
}

var restoreCmd = &cobra.Command{
	Use:   "restore BUCKET TARGET_DIR",
	Short: "Restore directories from S3",
	Long:  `Downloads and extracts backup archives from S3 with optional date-range filtering. Archived Glacier / Deep Archive objects must be thawed first using 'pics thaw'.`,
	Args:  cobra.ExactArgs(2),
	Run:   runRestore,
}

var (
	parseFlags struct {
		compressJPEGs bool
		jpegQuality   int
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
	parseCmd.Flags().IntVarP(&parseFlags.jpegQuality, "rate", "r", defaultParse.JPEGQuality, "JPEG compression quality (0-100)")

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

func runParse(cmd *cobra.Command, args []string) {
	sourceDir := args[0]
	targetDir := args[1]

	// Initialise exiftool for this command
	et, err := exiftool.NewExiftool()
	if err != nil {
		logger.Error("Failed to initialise exiftool", "error", err)
		os.Exit(1)
	}
	defer et.Close()

	fileStats := pics.NewFileStats()
	if err := fileStats.ValidateDirectories(sourceDir, targetDir); err != nil {
		logger.Error("Directory validation failed", "error", err)
		os.Exit(1)
	}

	opts := pics.DefaultParseOptions()
	opts.CompressJPEGs = parseFlags.compressJPEGs
	opts.JPEGQuality = parseFlags.jpegQuality

	sourceCount, err := fileStats.GetFileCount(sourceDir)
	if err != nil {
		logger.Error("Error counting source files", "error", err)
		os.Exit(1)
	}

	logger.Info("Starting media parsing", "source", sourceDir, "target", targetDir)
	organiser := pics.NewFileOrganiser(et)
	exifWriter := pics.NewExifWriter(et)
	parser := pics.NewMediaParser("", organiser, exifWriter)
	if err := parser.Parse(sourceDir, targetDir, opts); err != nil {
		logger.Error("Parse failed", "error", err)
		os.Exit(1)
	}

	targetCount, err := fileStats.GetFileCount(targetDir)
	if err != nil {
		logger.Error("Error counting target files", "error", err)
		os.Exit(1)
	}

	if sourceCount != targetCount {
		logger.Error("File count mismatch", "source_files", sourceCount, "target_files", targetCount, "difference", targetCount-sourceCount)
		os.Exit(1)
	}

	logger.Info("Processing completed successfully", "files_processed", sourceCount, "verification", "source and target file counts match")
}

func runRename(cmd *cobra.Command, args []string) {
	directory := args[0]
	newName := args[1]

	// Initialise exiftool for this command
	et, err := exiftool.NewExiftool()
	if err != nil {
		logger.Error("Failed to initialise exiftool", "error", err)
		os.Exit(1)
	}
	defer et.Close()

	renamer := pics.NewDirectoryRenamer(et)
	if err := renamer.RenameDirectory(directory, newName); err != nil {
		logger.Error("Rename failed", "error", err)
		os.Exit(1)
	}

	logger.Info("Rename completed successfully")
}

func runBackup(cmd *cobra.Command, args []string) {
	sourceDir := args[0]
	bucket := args[1]

	// Validate source directory exists
	if info, err := os.Stat(sourceDir); err != nil {
		logger.Error("Source directory does not exist", "directory", sourceDir, "error", err)
		os.Exit(1)
	} else if !info.IsDir() {
		logger.Error("Source path is not a directory", "path", sourceDir)
		os.Exit(1)
	}

	// Create backup instance
	ctx := context.Background()
	backup, err := pics.NewS3Backup(ctx)
	if err != nil {
		logger.Error("Failed to initialise backup", "error", err)
		os.Exit(1)
	}

	logger.Info("Starting backup", "source", sourceDir, "bucket", bucket, "max_concurrent", backupFlags.maxConcurrent)
	if err := backup.BackupDirectories(ctx, sourceDir, bucket, backupFlags.maxConcurrent, nil); err != nil {
		logger.Error("Backup failed", "error", err)
		os.Exit(1)
	}

	logger.Info("Backup completed successfully")
}

func runThaw(cmd *cobra.Command, args []string) {
	bucket := args[0]

	filter, err := parseRestoreFilter(thawFlags.fromFilter, thawFlags.toFilter)
	if err != nil {
		logger.Error("Invalid date filter", "error", err)
		os.Exit(1)
	}

	ctx := context.Background()
	backup, err := pics.NewS3Backup(ctx)
	if err != nil {
		logger.Error("Failed to initialise backup", "error", err)
		os.Exit(1)
	}

	opts := pics.DefaultThawOptions()
	opts.Filter = filter
	opts.Tier = pics.ThawTier(thawFlags.tier)
	opts.RestoreDays = thawFlags.restoreDays
	opts.MaxConcurrency = thawFlags.maxConcurrent

	logger.Info("Starting Glacier thaw", "bucket", bucket, "tier", opts.Tier, "restore_days", opts.RestoreDays, "max_concurrent", opts.MaxConcurrency, "filter", filter)
	if err := backup.ThawDirectories(ctx, bucket, opts, nil); err != nil {
		logger.Error("Thaw failed", "error", err)
		os.Exit(1)
	}

	logger.Info("Thaw request completed successfully")
}

func runRestore(cmd *cobra.Command, args []string) {
	bucket := args[0]
	targetDir := args[1]

	filter, err := parseRestoreFilter(restoreFlags.fromFilter, restoreFlags.toFilter)
	if err != nil {
		logger.Error("Invalid date filter", "error", err)
		os.Exit(1)
	}

	// Validate target directory exists
	if info, err := os.Stat(targetDir); err != nil {
		logger.Error("Target directory does not exist", "directory", targetDir, "error", err)
		os.Exit(1)
	} else if !info.IsDir() {
		logger.Error("Target path is not a directory", "path", targetDir)
		os.Exit(1)
	}

	// Create backup instance
	ctx := context.Background()
	backup, err := pics.NewS3Backup(ctx)
	if err != nil {
		logger.Error("Failed to initialise backup", "error", err)
		os.Exit(1)
	}

	logger.Info("Starting restore", "bucket", bucket, "target", targetDir, "max_concurrent", restoreFlags.maxConcurrent, "filter", filter)
	if err := backup.RestoreDirectories(ctx, bucket, targetDir, filter, restoreFlags.maxConcurrent, nil); err != nil {
		logger.Error("Restore failed", "error", err)
		os.Exit(1)
	}

	logger.Info("Restore completed successfully")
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
