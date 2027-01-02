package pics

// ParseOptions holds configuration options for parsing.
type ParseOptions struct {
	// CompressJPEGs enables JPEG compression.
	CompressJPEGs bool
	// JPEGQuality is the quality level for JPEG compression (0-100).
	JPEGQuality int
	// TempDir is the parent directory for the staging directory used while parsing.
	// When empty, staging happens in a hidden sibling of TARGET_DIR so that staged
	// files stay on the same filesystem and can be moved into TARGET_DIR atomically.
	TempDir string
	// MaxConcurrency is the maximum number of files to process concurrently (0 = unlimited).
	MaxConcurrency int
	// ProgressChan is an optional channel for receiving progress events.
	ProgressChan chan<- ProgressEvent
}

// DefaultParseOptions returns the default parsing options.
func DefaultParseOptions() ParseOptions {
	return ParseOptions{
		CompressJPEGs:  true,
		JPEGQuality:    50,
		MaxConcurrency: 100,
		ProgressChan:   nil,
	}
}

// ProgressEvent represents a progress update during file processing operations.
type ProgressEvent struct {
	// Stage indicates the current processing stage ("copying", "compressing", "organising", "renaming", "backing up", "thawing", "restoring").
	Stage string
	// Current is the number of items processed so far.
	Current int
	// Total is the total number of items to process.
	Total int
	// Message is a human-readable description of the current operation.
	Message string
	// File is the path of the file currently being processed.
	File string
}

// RestoreFilter defines the date range filter for restoring backups.
type RestoreFilter struct {
	// FromYear is the lower bound year (0 means no lower bound).
	FromYear int
	// FromMonth is the lower bound month (0 means January if FromYear is set).
	FromMonth int
	// ToYear is the upper bound year (0 means no upper bound).
	ToYear int
	// ToMonth is the upper bound month (0 means December if ToYear is set).
	ToMonth int
}

// ThawTier represents a Glacier / Deep Archive retrieval tier.
type ThawTier string

const (
	// ThawTierBulk is the lowest-cost retrieval tier (up to 48 hours for Deep Archive).
	ThawTierBulk ThawTier = "Bulk"
	// ThawTierStandard is the standard retrieval tier (up to 12 hours for Deep Archive).
	ThawTierStandard ThawTier = "Standard"
	// ThawTierExpedited is the fastest retrieval tier (supported for GLACIER Flexible Retrieval only).
	ThawTierExpedited ThawTier = "Expedited"
)

// ThawOptions configures Glacier and Deep Archive thaw (restore) requests.
type ThawOptions struct {
	// Filter restricts which archived directories to thaw by date range.
	Filter RestoreFilter
	// Tier is the Glacier retrieval tier (Bulk, Standard, or Expedited). Defaults to ThawTierBulk.
	Tier ThawTier
	// RestoreDays is the number of days thawed objects remain downloadable. Defaults to 7.
	RestoreDays int
	// MaxConcurrency is the maximum number of concurrent thaw operations. Defaults to 5.
	MaxConcurrency int
}

// DefaultThawOptions returns the default Glacier thaw options.
func DefaultThawOptions() ThawOptions {
	return ThawOptions{
		Tier:           ThawTierBulk,
		RestoreDays:    7,
		MaxConcurrency: 5,
	}
}
