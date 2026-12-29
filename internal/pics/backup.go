package pics

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/acm19/pics/internal/logger"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const (
	tempDirPrefix        = "pics_tmp_*"
	tempRestoreDirPrefix = "pics_restore_*"
	metadataSHA256Key    = "pics-sha256"

	// Switch from single-shot PutObject (5 GiB hard AWS limit) to multipart
	// upload above 100 MiB, using 64 MiB parts by default and scaling up
	// dynamically to stay within AWS's 10,000-part / 5 TiB limits.
	defaultMultipartThreshold int64 = 100 * 1024 * 1024
	defaultMultipartPartSize  int64 = 64 * 1024 * 1024
	maxMultipartPartSize      int64 = 5 * 1024 * 1024 * 1024
	maxMultipartParts         int64 = 10000
	maxS3ObjectSize           int64 = 5 * 1024 * 1024 * 1024 * 1024
	multipartAbortTimeout           = 30 * time.Second
)

// S3ClientInterface defines the S3 operations we use
// The real *s3.Client naturally satisfies this interface (duck typing)
type S3ClientInterface interface {
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	HeadObject(ctx context.Context, params *s3.HeadObjectInput, optFns ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	RestoreObject(ctx context.Context, params *s3.RestoreObjectInput, optFns ...func(*s3.Options)) (*s3.RestoreObjectOutput, error)
	CreateMultipartUpload(ctx context.Context, params *s3.CreateMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPart(ctx context.Context, params *s3.UploadPartInput, optFns ...func(*s3.Options)) (*s3.UploadPartOutput, error)
	CompleteMultipartUpload(ctx context.Context, params *s3.CompleteMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(ctx context.Context, params *s3.AbortMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

// Backup defines the interface for backing up and restoring directories
type Backup interface {
	// BackupDirectories backs up all subdirectories in the source directory
	BackupDirectories(ctx context.Context, sourceDir, bucket string, maxConcurrent int, progressChan chan<- ProgressEvent) error
	// ThawDirectories initiates Glacier / Deep Archive restore requests for matching archived objects
	ThawDirectories(ctx context.Context, bucket string, opts ThawOptions, progressChan chan<- ProgressEvent) error
	// RestoreDirectories restores directories to target directory
	RestoreDirectories(ctx context.Context, bucket, targetDir string, filter RestoreFilter, maxConcurrent int, progressChan chan<- ProgressEvent) error
}

// s3Backup implements the Backup interface for AWS S3
type s3Backup struct {
	client             S3ClientInterface
	extensions         Extensions
	multipartThreshold int64
	multipartPartSize  int64
}

// NewS3Backup creates a new S3 Backup instance
func NewS3Backup(ctx context.Context) (Backup, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}
	return &s3Backup{
		client:     s3.NewFromConfig(cfg),
		extensions: NewExtensions(),
	}, nil
}

// Helper functions

// createTempDir creates a temporary directory with cleanup
func createTempDir(pattern string) (string, func(), error) {
	tmpDir, err := os.MkdirTemp("", pattern)
	if err != nil {
		return "", nil, fmt.Errorf("failed to create temp directory: %w", err)
	}

	cleanup := func() {
		logger.Debug("Cleaning up temporary directory", "path", tmpDir)
		if err := os.RemoveAll(tmpDir); err != nil {
			logger.Error("Failed to remove temporary directory", "path", tmpDir, "error", err)
		}
	}

	return tmpDir, cleanup, nil
}

// progressReporter emits monotonically increasing progress events safely across concurrent workers.
type progressReporter struct {
	mu      sync.Mutex
	current int
	total   int
	stage   string
	ch      chan<- ProgressEvent
}

func newProgressReporter(ch chan<- ProgressEvent, stage string, total int) *progressReporter {
	return &progressReporter{
		ch:    ch,
		stage: stage,
		total: total,
	}
}

func (p *progressReporter) advance(file, messageFormat string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.current++
	if p.ch == nil {
		return
	}
	select {
	case p.ch <- ProgressEvent{
		Stage:   p.stage,
		Current: p.current,
		Total:   p.total,
		Message: fmt.Sprintf(messageFormat, p.current, p.total),
		File:    file,
	}:
	default:
		logger.Debug("Progress event dropped (channel full)", "stage", p.stage)
	}
}

// runWorkerPool runs a worker pool and collects results
func runWorkerPool[T any](ctx context.Context, jobs []T, maxConcurrent int, workerFunc func(T) error) error {
	if maxConcurrent <= 0 {
		return fmt.Errorf("maxConcurrent must be positive, got %d", maxConcurrent)
	}
	if len(jobs) == 0 {
		return nil
	}

	workerCount := min(maxConcurrent, len(jobs))
	jobsChan := make(chan T, len(jobs))
	results := make(chan error, len(jobs))
	var wg sync.WaitGroup

	// Start workers
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobsChan {
				if ctx.Err() != nil {
					return
				}
				results <- workerFunc(job)
			}
		}()
	}

	// Send jobs
	for _, job := range jobs {
		jobsChan <- job
	}
	close(jobsChan)

	// Wait for completion
	wg.Wait()
	close(results)

	// Collect errors
	var errs []error
	successCount := 0
	for err := range results {
		if err != nil {
			errs = append(errs, err)
		} else {
			successCount++
		}
	}

	// Include context cancellation once even if many queued jobs were skipped.
	if ctxErr := ctx.Err(); ctxErr != nil {
		hasCtxErr := false
		for _, err := range errs {
			if errors.Is(err, ctxErr) {
				hasCtxErr = true
				break
			}
		}
		if !hasCtxErr {
			errs = append(errs, ctxErr)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("completed with %d successes and %d failures: %w", successCount, len(errs), errors.Join(errs...))
	}

	return nil
}

// BackupDirectories backs up all subdirectories to S3 in parallel
func (b *s3Backup) BackupDirectories(ctx context.Context, sourceDir, bucket string, maxConcurrent int, progressChan chan<- ProgressEvent) error {
	if maxConcurrent <= 0 {
		return fmt.Errorf("maxConcurrent must be positive, got %d", maxConcurrent)
	}

	// Find all subdirectories
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return fmt.Errorf("failed to read source directory: %w", err)
	}

	var directories []string
	for _, entry := range entries {
		if entry.IsDir() {
			directories = append(directories, entry.Name())
		}
	}

	if len(directories) == 0 {
		logger.Info("No directories found to backup")
		return nil
	}

	logger.Info("Starting S3 backup", "directories", len(directories), "bucket", bucket, "concurrency", maxConcurrent)

	// Track progress
	progress := newProgressReporter(progressChan, "backing up", len(directories))

	// Run worker pool
	err = runWorkerPool(ctx, directories, maxConcurrent, func(dirName string) error {
		logger.Debug("Processing directory", "directory", dirName)
		progress.advance(dirName, "Backing up directory %d of %d")

		if err := b.backupDirectory(ctx, sourceDir, dirName, bucket); err != nil {
			logger.Error("Failed to backup directory", "directory", dirName, "error", err)
			return fmt.Errorf("directory %s: %w", dirName, err)
		}

		return nil
	})

	if err != nil {
		logger.Error("Backup completed with errors", "error", err)
		return err
	}

	logger.Info("Backup completed successfully", "directories_backed_up", len(directories))
	return nil
}

// countMediaFiles counts images, videos, and live videos in a directory
func (b *s3Backup) countMediaFiles(dirPath string) (images int, videos int, liveVideos int, err error) {
	// Count images
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return 0, 0, 0, err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filePath := filepath.Join(dirPath, entry.Name())
		if b.extensions.IsImage(filePath) {
			images++
		}
	}

	// Count regular videos in videos subdirectory
	videos, err = b.countVideosInDir(filepath.Join(dirPath, videosDirName))
	if err != nil {
		return 0, 0, 0, err
	}

	// Count live videos in live_videos subdirectory
	liveVideos, err = b.countVideosInDir(filepath.Join(dirPath, liveVideosDirName))
	if err != nil {
		return 0, 0, 0, err
	}

	return images, videos, liveVideos, nil
}

// countVideosInDir counts supported video files in a subdirectory if it exists
func (b *s3Backup) countVideosInDir(dir string) (int, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}

	videoEntries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}

	count := 0
	for _, entry := range videoEntries {
		if entry.IsDir() {
			continue
		}
		filePath := filepath.Join(dir, entry.Name())
		if b.extensions.IsVideo(filePath) {
			count++
		}
	}

	return count, nil
}

// backupDirectory backs up a single directory to S3
func (b *s3Backup) backupDirectory(ctx context.Context, sourceDir, dirName, bucket string) error {
	dirPath := filepath.Join(sourceDir, dirName)

	// Count media files
	imageCount, videoCount, liveVideoCount, err := b.countMediaFiles(dirPath)
	if err != nil {
		return fmt.Errorf("failed to count media files: %w", err)
	}

	// Build S3 key with counts
	s3Key := fmt.Sprintf("%s (%d images, %d videos, %d live videos).tar.gz", dirName, imageCount, videoCount, liveVideoCount)

	// Create temporary directory
	tmpDir, cleanup, err := createTempDir(tempDirPrefix)
	if err != nil {
		return err
	}
	defer cleanup()

	archivePath := filepath.Join(tmpDir, filepath.Base(s3Key))
	logger.Info("Creating archive", "directory", dirName, "images", imageCount, "videos", videoCount, "live_videos", liveVideoCount)

	if err := b.createTarGz(dirPath, archivePath); err != nil {
		return fmt.Errorf("failed to create tar.gz: %w", err)
	}

	// Calculate archive checksums in a single streaming pass.
	checksums, err := b.calculateArchiveChecksums(archivePath)
	if err != nil {
		return fmt.Errorf("failed to calculate archive checksums: %w", err)
	}

	// Check if object already exists in S3 with matching content.
	headOutput, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(s3Key),
	})

	if err == nil {
		if err := b.verifyRemoteObjectHash(s3Key, checksums, headOutput); err != nil {
			return err
		}
		logger.Info("Object already exists in S3 with matching hash, skipping", "directory", dirName, "key", s3Key, "sha256", checksums.sha256Hex)
		return nil
	} else if !isNotFoundError(err) {
		return fmt.Errorf("failed to check S3 object existence: %w", err)
	}

	// Upload to S3
	logger.Info("Uploading to S3", "directory", dirName, "bucket", bucket, "key", s3Key, "sha256", checksums.sha256Hex)
	if err := b.uploadToS3(ctx, archivePath, bucket, s3Key, checksums); err != nil {
		return fmt.Errorf("failed to upload to S3: %w", err)
	}

	logger.Info("Successfully backed up directory", "directory", dirName, "key", s3Key)
	return nil
}

// extractETag safely extracts ETag value, removing quotes
func (b *s3Backup) extractETag(etag *string) string {
	if etag == nil || *etag == "" {
		return ""
	}
	etagValue := *etag
	// Remove quotes if present
	if len(etagValue) >= 2 && etagValue[0] == '"' && etagValue[len(etagValue)-1] == '"' {
		return etagValue[1 : len(etagValue)-1]
	}
	return etagValue
}

type archiveChecksums struct {
	md5Hex       string
	sha256Hex    string
	sha256Base64 string
	size         int64
}

// calculateArchiveChecksums computes SHA-256 and MD5 digests plus byte size in a single pass.
func (b *s3Backup) calculateArchiveChecksums(filePath string) (archiveChecksums, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return archiveChecksums{}, err
	}
	defer file.Close()

	md5Hash := md5.New()
	sha256Hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(md5Hash, sha256Hash), file)
	if err != nil {
		return archiveChecksums{}, err
	}

	shaSum := sha256Hash.Sum(nil)
	return archiveChecksums{
		md5Hex:       hex.EncodeToString(md5Hash.Sum(nil)),
		sha256Hex:    hex.EncodeToString(shaSum),
		sha256Base64: base64.StdEncoding.EncodeToString(shaSum),
		size:         n,
	}, nil
}

// calculateMD5 calculates the MD5 hash of a file
func (b *s3Backup) calculateMD5(filePath string) (string, error) {
	checksums, err := b.calculateArchiveChecksums(filePath)
	if err != nil {
		return "", err
	}
	return checksums.md5Hex, nil
}

func extractMetadataValue(metadata map[string]string, targetKey string) string {
	for k, v := range metadata {
		if strings.EqualFold(k, targetKey) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isPlainMD5ETag(etag string) bool {
	if len(etag) != 32 || strings.Contains(etag, "-") {
		return false
	}
	_, err := hex.DecodeString(etag)
	return err == nil
}

func isKMSEncrypted(sse types.ServerSideEncryption) bool {
	return sse == types.ServerSideEncryptionAwsKms || sse == types.ServerSideEncryptionAwsKmsDsse
}

// verifyRemoteObjectHash checks whether an existing S3 object matches local archive checksums.
func (b *s3Backup) verifyRemoteObjectHash(s3Key string, local archiveChecksums, headOutput *s3.HeadObjectOutput) error {
	// Prefer the whole-object SHA-256 stored in user metadata because it remains
	// stable across multipart uploads and KMS-encrypted objects.
	if remoteSHA256 := strings.ToLower(extractMetadataValue(headOutput.Metadata, metadataSHA256Key)); remoteSHA256 != "" {
		if remoteSHA256 == local.sha256Hex {
			return nil
		}
		return fmt.Errorf("hash mismatch for '%s': S3 object exists with different content (local sha256: %s, remote sha256: %s). Manual intervention required", s3Key, local.sha256Hex, remoteSHA256)
	}

	// Fall back to legacy ETag comparison only for single-part, non-KMS objects.
	remoteETag := b.extractETag(headOutput.ETag)
	if remoteETag == "" {
		return fmt.Errorf("S3 object exists but ETag is missing")
	}
	if isKMSEncrypted(headOutput.ServerSideEncryption) || !isPlainMD5ETag(remoteETag) {
		return fmt.Errorf("cannot verify existing S3 object '%s': missing %s metadata and ETag %q is not a plain single-part MD5 (multipart or KMS-encrypted object). Manual intervention required", s3Key, metadataSHA256Key, remoteETag)
	}
	if strings.EqualFold(remoteETag, local.md5Hex) {
		return nil
	}
	return fmt.Errorf("hash mismatch for '%s': S3 object exists with different content (local: %s, remote: %s). Manual intervention required", s3Key, local.md5Hex, remoteETag)
}

// isNotFoundError checks if the error is a NotFound error
func isNotFoundError(err error) bool {
	if err == nil {
		return false
	}

	// Check for NotFound type directly
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}

	// Check for smithy API error with 404 status code
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		if apiErr.ErrorCode() == "NotFound" {
			return true
		}
	}

	// Check error message as fallback
	errMsg := err.Error()
	if strings.Contains(errMsg, "NotFound") || strings.Contains(errMsg, "StatusCode: 404") {
		return true
	}

	return false
}

// createTarGz creates a tar.gz archive of a directory
func (b *s3Backup) createTarGz(sourceDir, targetFile string) error {
	file, err := os.Create(targetFile)
	if err != nil {
		return err
	}
	defer file.Close()

	gzWriter := gzip.NewWriter(file)
	defer gzWriter.Close()

	tarWriter := tar.NewWriter(gzWriter)
	defer tarWriter.Close()

	// Get the base directory name to include in archive paths
	baseName := filepath.Base(sourceDir)

	return filepath.Walk(sourceDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Create tar header
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}

		// Update header name to include base directory name
		relPath, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}

		// Include the directory name in the archive path
		if relPath == "." {
			header.Name = baseName
		} else {
			header.Name = filepath.Join(baseName, relPath)
		}

		// Write header
		if err := tarWriter.WriteHeader(header); err != nil {
			return err
		}

		// If not a regular file, skip writing content
		if !info.Mode().IsRegular() {
			return nil
		}

		// Write file content
		f, err := os.Open(path)
		if err != nil {
			return err
		}

		// Copy file content and close immediately (not defer in loop)
		_, copyErr := io.Copy(tarWriter, f)
		f.Close()

		if copyErr != nil {
			return copyErr
		}

		return nil
	})
}

func (b *s3Backup) effectiveMultipartThreshold() int64 {
	if b.multipartThreshold > 0 {
		return b.multipartThreshold
	}
	return defaultMultipartThreshold
}

func (b *s3Backup) effectiveMultipartPartSize() int64 {
	if b.multipartPartSize > 0 {
		return b.multipartPartSize
	}
	return defaultMultipartPartSize
}

// computeMultipartPartSize chooses a part size that keeps part count within AWS S3's 10,000-part limit.
func computeMultipartPartSize(fileSize, preferredPartSize int64) (int64, error) {
	if fileSize > maxS3ObjectSize {
		return 0, fmt.Errorf("archive size %d bytes exceeds S3 maximum object size of %d bytes", fileSize, maxS3ObjectSize)
	}
	partSize := preferredPartSize
	if partSize <= 0 {
		partSize = defaultMultipartPartSize
	}
	minForLimit := (fileSize + maxMultipartParts - 1) / maxMultipartParts
	if minForLimit > partSize {
		partSize = minForLimit
	}
	if partSize > maxMultipartPartSize {
		return 0, fmt.Errorf("computed multipart part size %d exceeds S3 maximum of %d bytes", partSize, maxMultipartPartSize)
	}
	return partSize, nil
}

// uploadToS3 uploads a file to S3 directly into Glacier Deep Archive storage class,
// switching automatically to multipart upload above the configured threshold.
func (b *s3Backup) uploadToS3(ctx context.Context, filePath, bucket, key string, checksums archiveChecksums) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	if checksums.size > b.effectiveMultipartThreshold() {
		return b.uploadMultipartToS3(ctx, file, checksums.size, bucket, key, checksums)
	}

	_, err = b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:            aws.String(bucket),
		Key:               aws.String(key),
		Body:              file,
		StorageClass:      types.StorageClassDeepArchive,
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
		ChecksumSHA256:    aws.String(checksums.sha256Base64),
		Metadata: map[string]string{
			metadataSHA256Key: checksums.sha256Hex,
		},
	})

	return err
}

func (b *s3Backup) uploadMultipartToS3(ctx context.Context, file *os.File, fileSize int64, bucket, key string, checksums archiveChecksums) error {
	if fileSize <= 0 {
		return fmt.Errorf("cannot initiate multipart upload for empty archive")
	}

	partSize, err := computeMultipartPartSize(fileSize, b.effectiveMultipartPartSize())
	if err != nil {
		return err
	}

	createOut, err := b.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:            aws.String(bucket),
		Key:               aws.String(key),
		StorageClass:      types.StorageClassDeepArchive,
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
		Metadata: map[string]string{
			metadataSHA256Key: checksums.sha256Hex,
		},
	})
	if err != nil {
		return fmt.Errorf("failed to initiate multipart upload: %w", err)
	}
	if createOut == nil || createOut.UploadId == nil || *createOut.UploadId == "" {
		return fmt.Errorf("S3 CreateMultipartUpload returned an empty upload ID")
	}
	uploadID := *createOut.UploadId

	abortUpload := func() {
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), multipartAbortTimeout)
		defer cancel()
		if _, abortErr := b.client.AbortMultipartUpload(abortCtx, &s3.AbortMultipartUploadInput{
			Bucket:   aws.String(bucket),
			Key:      aws.String(key),
			UploadId: aws.String(uploadID),
		}); abortErr != nil {
			logger.Warn("Failed to abort incomplete multipart upload", "bucket", bucket, "key", key, "upload_id", uploadID, "error", abortErr)
		}
	}

	var completedParts []types.CompletedPart
	var partNumber int32 = 1

	// Stream each part via io.NewSectionReader instead of buffering full parts
	// in memory, keeping worker RAM bounded while remaining rewindable on retry.
	for offset := int64(0); offset < fileSize; offset += partSize {
		if err := ctx.Err(); err != nil {
			abortUpload()
			return err
		}

		chunkSize := min(partSize, fileSize-offset)
		partHash := sha256.New()
		written, hashErr := io.Copy(partHash, io.NewSectionReader(file, offset, chunkSize))
		if hashErr != nil {
			abortUpload()
			return fmt.Errorf("failed to hash archive part %d: %w", partNumber, hashErr)
		}
		if written != chunkSize {
			abortUpload()
			return fmt.Errorf("archive truncated while hashing part %d: expected %d bytes, got %d", partNumber, chunkSize, written)
		}
		partSHA256 := base64.StdEncoding.EncodeToString(partHash.Sum(nil))

		partOut, uploadErr := b.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket:            aws.String(bucket),
			Key:               aws.String(key),
			UploadId:          aws.String(uploadID),
			PartNumber:        aws.Int32(partNumber),
			Body:              io.NewSectionReader(file, offset, chunkSize),
			ContentLength:     aws.Int64(chunkSize),
			ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
			ChecksumSHA256:    aws.String(partSHA256),
		})
		if uploadErr != nil {
			abortUpload()
			return fmt.Errorf("failed to upload part %d: %w", partNumber, uploadErr)
		}
		if partOut == nil || partOut.ETag == nil || *partOut.ETag == "" {
			abortUpload()
			return fmt.Errorf("S3 UploadPart %d returned an empty ETag", partNumber)
		}

		completedParts = append(completedParts, types.CompletedPart{
			PartNumber:     aws.Int32(partNumber),
			ETag:           partOut.ETag,
			ChecksumSHA256: aws.String(partSHA256),
		})
		partNumber++
	}

	if _, err := b.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:   aws.String(bucket),
		Key:      aws.String(key),
		UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{
			Parts: completedParts,
		},
	}); err != nil {
		abortUpload()
		return fmt.Errorf("failed to complete multipart upload: %w", err)
	}

	return nil
}

type archiveState int

const (
	archiveStateReady archiveState = iota
	archiveStateArchived
	archiveStateThawing
)

func isArchivedStorageClass(sc types.ObjectStorageClass) bool {
	return sc == types.ObjectStorageClassGlacier || sc == types.ObjectStorageClassDeepArchive
}

func parseRestoreHeader(restore *string) archiveState {
	if restore == nil || *restore == "" {
		return archiveStateArchived
	}
	header := *restore
	if strings.Contains(header, `ongoing-request="true"`) {
		return archiveStateThawing
	}
	if !strings.Contains(header, `ongoing-request="false"`) {
		return archiveStateArchived
	}

	const expiryPrefix = `expiry-date="`
	idx := strings.Index(header, expiryPrefix)
	if idx == -1 {
		return archiveStateArchived
	}
	rest := header[idx+len(expiryPrefix):]
	endIdx := strings.IndexByte(rest, '"')
	if endIdx == -1 {
		return archiveStateArchived
	}

	expiry, err := time.Parse(time.RFC1123, rest[:endIdx])
	if err != nil || !expiry.After(time.Now().UTC()) {
		return archiveStateArchived
	}
	return archiveStateReady
}

func parseThawTier(tier ThawTier) (types.Tier, error) {
	switch strings.ToLower(strings.TrimSpace(string(tier))) {
	case "", strings.ToLower(string(ThawTierBulk)):
		return types.TierBulk, nil
	case strings.ToLower(string(ThawTierStandard)):
		return types.TierStandard, nil
	case strings.ToLower(string(ThawTierExpedited)):
		return types.TierExpedited, nil
	default:
		return "", fmt.Errorf("invalid retrieval tier %q (expected %s, %s, or %s)", tier, ThawTierBulk, ThawTierStandard, ThawTierExpedited)
	}
}

func isRestoreAlreadyInProgressError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "RestoreAlreadyInProgress" {
		return true
	}
	return strings.Contains(err.Error(), "RestoreAlreadyInProgress")
}

// listFilteredObjects lists all S3 objects in bucket matching filter.
func (b *s3Backup) listFilteredObjects(ctx context.Context, bucket string, filter RestoreFilter) ([]types.Object, error) {
	logger.Info("Listing objects in S3 bucket", "bucket", bucket)
	var allObjects []types.Object
	paginator := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(bucket),
	})

	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list objects: %w", err)
		}
		allObjects = append(allObjects, page.Contents...)
	}

	var matched []types.Object
	for _, obj := range allObjects {
		if obj.Key == nil {
			continue
		}
		if b.matchesFilter(*obj.Key, filter) {
			matched = append(matched, obj)
		}
	}

	return matched, nil
}

// getArchiveStatus returns whether an S3 object is ready to download, archived, or currently thawing.
func (b *s3Backup) getArchiveStatus(ctx context.Context, bucket string, obj types.Object) (archiveState, error) {
	if !isArchivedStorageClass(obj.StorageClass) {
		return archiveStateReady, nil
	}

	headOut, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(bucket),
		Key:    obj.Key,
	})
	if err != nil {
		logger.Error("Failed to check archive status", "key", *obj.Key, "error", err)
		return archiveStateArchived, fmt.Errorf("failed to check restore status for %s: %w", *obj.Key, err)
	}

	return parseRestoreHeader(headOut.Restore), nil
}

// ThawDirectories initiates Glacier / Deep Archive restore requests for matching archived objects.
func (b *s3Backup) ThawDirectories(ctx context.Context, bucket string, opts ThawOptions, progressChan chan<- ProgressEvent) error {
	defaults := DefaultThawOptions()

	tier, err := parseThawTier(opts.Tier)
	if err != nil {
		return err
	}

	restoreDays := opts.RestoreDays
	if restoreDays == 0 {
		restoreDays = defaults.RestoreDays
	}
	if restoreDays < 0 || restoreDays > math.MaxInt32 {
		return fmt.Errorf("restore days must be between 1 and %d, got %d", math.MaxInt32, restoreDays)
	}

	maxConcurrent := opts.MaxConcurrency
	if maxConcurrent <= 0 {
		maxConcurrent = defaults.MaxConcurrency
	}

	objectsToThaw, err := b.listFilteredObjects(ctx, bucket, opts.Filter)
	if err != nil {
		return err
	}

	if len(objectsToThaw) == 0 {
		logger.Info("No objects found matching filter")
		return nil
	}

	if tier == types.TierExpedited {
		for _, obj := range objectsToThaw {
			if obj.StorageClass == types.ObjectStorageClassDeepArchive {
				return fmt.Errorf("Expedited retrieval tier is not supported for DEEP_ARCHIVE object %q (use Bulk or Standard)", *obj.Key)
			}
		}
	}

	logger.Info("Starting Glacier thaw", "objects", len(objectsToThaw), "bucket", bucket, "tier", tier, "restore_days", restoreDays, "concurrency", maxConcurrent)

	progress := newProgressReporter(progressChan, "thawing", len(objectsToThaw))
	var requestedCount atomic.Int64
	var inProgressCount atomic.Int64
	var alreadyReadyCount atomic.Int64

	err = runWorkerPool(ctx, objectsToThaw, maxConcurrent, func(obj types.Object) error {
		key := *obj.Key
		progress.advance(key, "Checking thaw status %d of %d")

		state, err := b.getArchiveStatus(ctx, bucket, obj)
		if err != nil {
			return err
		}

		switch state {
		case archiveStateReady:
			alreadyReadyCount.Add(1)
			logger.Info("Object is already readable, skipping thaw", "key", key)
			return nil
		case archiveStateThawing:
			inProgressCount.Add(1)
			logger.Info("Object thaw already in progress", "key", key)
			return nil
		}

		_, err = b.client.RestoreObject(ctx, &s3.RestoreObjectInput{
			Bucket: aws.String(bucket),
			Key:    aws.String(key),
			RestoreRequest: &types.RestoreRequest{
				Days: aws.Int32(int32(restoreDays)),
				GlacierJobParameters: &types.GlacierJobParameters{
					Tier: tier,
				},
			},
		})
		if err != nil {
			if isRestoreAlreadyInProgressError(err) {
				inProgressCount.Add(1)
				logger.Info("Object thaw already in progress", "key", key)
				return nil
			}
			logger.Error("Failed to initiate thaw", "key", key, "error", err)
			return fmt.Errorf("object %s: %w", key, err)
		}

		requestedCount.Add(1)
		logger.Info("Initiated Glacier thaw", "key", key, "tier", tier, "restore_days", restoreDays)
		return nil
	})

	if err != nil {
		logger.Error("Thaw completed with errors", "error", err)
		return err
	}

	logger.Info("Thaw check complete",
		"requested", requestedCount.Load(),
		"in_progress", inProgressCount.Load(),
		"already_ready", alreadyReadyCount.Load(),
		"tier", tier,
		"restore_days", restoreDays)
	return nil
}

// RestoreDirectories restores directories from S3 to target directory
func (b *s3Backup) RestoreDirectories(ctx context.Context, bucket, targetDir string, filter RestoreFilter, maxConcurrent int, progressChan chan<- ProgressEvent) error {
	if maxConcurrent <= 0 {
		return fmt.Errorf("maxConcurrent must be positive, got %d", maxConcurrent)
	}
	info, err := os.Stat(targetDir)
	if err != nil {
		return fmt.Errorf("invalid target directory %s: %w", targetDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("target path is not a directory: %s", targetDir)
	}

	objectsToRestore, err := b.listFilteredObjects(ctx, bucket, filter)
	if err != nil {
		return err
	}

	if len(objectsToRestore) == 0 {
		logger.Info("No objects found matching filter")
		return nil
	}

	// Verify upfront that all archived objects are thawed before downloading anything
	var needsThaw atomic.Int64
	var stillThawing atomic.Int64
	if err := runWorkerPool(ctx, objectsToRestore, maxConcurrent, func(obj types.Object) error {
		state, err := b.getArchiveStatus(ctx, bucket, obj)
		if err != nil {
			return err
		}
		switch state {
		case archiveStateArchived:
			needsThaw.Add(1)
		case archiveStateThawing:
			stillThawing.Add(1)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to check archive status: %w", err)
	}

	archivedCount := needsThaw.Load()
	thawingCount := stillThawing.Load()
	if archivedCount > 0 && thawingCount > 0 {
		return fmt.Errorf("%d archived object(s) must be thawed first and %d are still thawing; run 'pics thaw %s' and retry once thawing completes", archivedCount, thawingCount, bucket)
	}
	if archivedCount > 0 {
		return fmt.Errorf("%d archived object(s) must be thawed before restoring; run 'pics thaw %s' first", archivedCount, bucket)
	}
	if thawingCount > 0 {
		return fmt.Errorf("%d archived object(s) are still thawing in Glacier; retry 'pics restore' once thawing completes", thawingCount)
	}

	logger.Info("Starting restore", "objects", len(objectsToRestore), "target", targetDir, "concurrency", maxConcurrent)

	// Track progress
	progress := newProgressReporter(progressChan, "restoring", len(objectsToRestore))

	// Run worker pool
	err = runWorkerPool(ctx, objectsToRestore, maxConcurrent, func(obj types.Object) error {
		logger.Debug("Processing object", "key", *obj.Key)
		progress.advance(*obj.Key, "Restoring directory %d of %d")

		if err := b.restoreObject(ctx, bucket, targetDir, *obj.Key); err != nil {
			logger.Error("Failed to restore object", "key", *obj.Key, "error", err)
			return fmt.Errorf("object %s: %w", *obj.Key, err)
		}

		return nil
	})

	if err != nil {
		logger.Error("Restore completed with errors", "error", err)
		return err
	}

	logger.Info("Restore completed successfully", "directories_restored", len(objectsToRestore))
	return nil
}

// restoreObject downloads and extracts a single object from S3
func (b *s3Backup) restoreObject(ctx context.Context, bucket, targetDir, key string) error {
	// Extract directory name from key (remove " (X images, Y videos, Z live videos).tar.gz" suffix)
	dirName := b.extractDirNameFromKey(key)
	if dirName == "" {
		return fmt.Errorf("invalid or unsafe directory name in S3 key: %s", key)
	}

	targetDirInfo, err := os.Stat(targetDir)
	if err != nil {
		return fmt.Errorf("invalid target directory %s: %w", targetDir, err)
	}
	if !targetDirInfo.IsDir() {
		return fmt.Errorf("target path is not a directory: %s", targetDir)
	}

	targetPath := filepath.Join(targetDir, dirName)

	// Check if directory (or symlink, including dangling symlinks) already exists
	if _, err := os.Lstat(targetPath); err == nil {
		return fmt.Errorf("directory already exists: %s", targetPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to inspect target directory %s: %w", targetPath, err)
	}

	// Create temporary directory for download
	tmpDir, cleanup, err := createTempDir(tempRestoreDirPrefix)
	if err != nil {
		return err
	}
	defer cleanup()

	// Download from S3
	archivePath := filepath.Join(tmpDir, filepath.Base(key))
	logger.Info("Downloading from S3", "key", key, "target", archivePath)

	result, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("failed to download from S3: %w", err)
	}
	defer result.Body.Close()

	file, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("failed to create archive file: %w", err)
	}

	if _, err := io.Copy(file, result.Body); err != nil {
		_ = file.Close()
		return fmt.Errorf("failed to write archive: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("failed to close archive file: %w", err)
	}

	// Extract into a sibling staging directory so failed restores never leave
	// partial directories at targetPath that would block retries
	stagingDir, err := os.MkdirTemp(targetDir, ".pics_restore_staging_*")
	if err != nil {
		return fmt.Errorf("failed to create restore staging directory: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(stagingDir); rmErr != nil {
			logger.Warn("Failed to clean up restore staging directory", "dir", stagingDir, "error", rmErr)
		}
	}()

	logger.Info("Extracting archive", "archive", archivePath, "target", stagingDir)
	if err := b.extractTarGz(archivePath, stagingDir); err != nil {
		return fmt.Errorf("failed to extract archive: %w", err)
	}

	stagedPath := filepath.Join(stagingDir, dirName)
	info, err := os.Stat(stagedPath)
	if err != nil {
		return fmt.Errorf("archive did not contain expected directory %q: %w", dirName, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("archive entry %q is not a directory", dirName)
	}

	if err := os.Rename(stagedPath, targetPath); err != nil {
		return fmt.Errorf("failed to move restored directory into place: %w", err)
	}

	logger.Info("Successfully restored directory", "directory", dirName)
	return nil
}

// parseStrictUint parses an unsigned base-10 integer whose length lies within [minLen, maxLen].
func parseStrictUint(s string, minLen, maxLen int) (int, bool) {
	if len(s) < minLen || len(s) > maxLen {
		return 0, false
	}
	value := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch < '0' || ch > '9' {
			return 0, false
		}
		value = value*10 + int(ch-'0')
	}
	return value, true
}

// backupKeyCountsSuffix matches the optional trailing media counts suffix added during backup.
var backupKeyCountsSuffix = regexp.MustCompile(` \(\d+ images(?:, \d+ videos(?:, \d+ live videos)?)?\)$`)

// parseDirNameFromKey validates an S3 backup key and returns the restored directory name
// without logging, for quiet filtering during bucket scans.
func parseDirNameFromKey(key string) (string, bool) {
	// Reject path separators, volume prefixes, or NUL bytes on the full key before stripping suffixes.
	if strings.ContainsAny(key, "/\\:\x00") {
		return "", false
	}
	name, ok := strings.CutSuffix(key, ".tar.gz")
	if !ok {
		return "", false
	}
	name = backupKeyCountsSuffix.ReplaceAllString(name, "")
	if name == "" || name == "." || name == ".." || !filepath.IsLocal(name) {
		return "", false
	}
	return name, true
}

// matchesFilter checks if an S3 key matches the date filter
func (b *s3Backup) matchesFilter(key string, filter RestoreFilter) bool {
	dirName, ok := parseDirNameFromKey(key)
	if !ok {
		return false
	}

	// Parse strict 4-digit year (>= 1000) and 1-2 digit month from directory name (format: "YYYY MM Month DD ...")
	parts := strings.Fields(dirName)
	if len(parts) < 2 {
		return false
	}

	year, ok := parseStrictUint(parts[0], 4, 4)
	if !ok || year < 1000 {
		return false
	}
	month, ok := parseStrictUint(parts[1], 1, 2)
	if !ok || month < 1 || month > 12 {
		return false
	}

	// Check lower bound
	if filter.FromYear > 0 {
		fromMonth := filter.FromMonth
		if fromMonth == 0 {
			fromMonth = 1 // Default to January
		}
		if year < filter.FromYear || (year == filter.FromYear && month < fromMonth) {
			return false
		}
	}

	// Check upper bound
	if filter.ToYear > 0 {
		toMonth := filter.ToMonth
		if toMonth == 0 {
			toMonth = 12 // Default to December
		}
		if year > filter.ToYear || (year == filter.ToYear && month > toMonth) {
			return false
		}
	}

	return true
}

// extractDirNameFromKey extracts directory name from S3 key
func (b *s3Backup) extractDirNameFromKey(key string) string {
	name, ok := parseDirNameFromKey(key)
	if !ok {
		logger.Error("Invalid directory name extracted from S3 key", "key", key)
		return ""
	}
	return name
}

// validateTarEntryName validates a tar header name and returns a clean relative path.
func validateTarEntryName(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") || filepath.IsAbs(name) {
		return "", fmt.Errorf("unsafe tar entry name: %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("tar entry name contains path traversal: %q", name)
		}
	}
	clean := filepath.Clean(name)
	if clean == "." || !filepath.IsLocal(clean) {
		return "", fmt.Errorf("tar entry name is not a local path: %q", name)
	}
	return clean, nil
}

// mkdirAllInRoot creates dir and any missing parent directories confined inside root.
func mkdirAllInRoot(root *os.Root, dir string, perm os.FileMode) error {
	if dir == "" || dir == "." {
		return nil
	}
	current := ""
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if current == "" {
			current = part
		} else {
			current = filepath.Join(current, part)
		}
		err := root.Mkdir(current, perm)
		if err == nil {
			continue
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		info, statErr := root.Lstat(current)
		if statErr != nil {
			return statErr
		}
		if !info.IsDir() {
			return fmt.Errorf("path %q exists and is not a directory", current)
		}
	}
	return nil
}

// extractTarGz extracts a tar.gz archive safely confined inside targetDir.
// Callers must pass a private staging directory so os.Chtimes (used for Go 1.24
// compatibility before (*os.Root).Chtimes) cannot race with concurrent writers.
func (b *s3Backup) extractTarGz(archivePath, targetDir string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()

	bufReader := bufio.NewReader(file)
	gzReader, err := gzip.NewReader(bufReader)
	if err != nil {
		return err
	}
	defer gzReader.Close()
	gzReader.Multistream(false)

	root, err := os.OpenRoot(targetDir)
	if err != nil {
		return err
	}
	defer root.Close()

	tarReader := tar.NewReader(gzReader)

	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		// Skip PAX global extended headers surfaced by archive/tar.
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}

		relPath, err := validateTarEntryName(header.Name)
		if err != nil {
			return err
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := mkdirAllInRoot(root, relPath, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := mkdirAllInRoot(root, filepath.Dir(relPath), 0o755); err != nil {
				return err
			}

			fileMode := os.FileMode(header.Mode) & os.ModePerm
			if fileMode == 0 {
				fileMode = 0o644
			}

			outFile, err := root.OpenFile(relPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, fileMode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(outFile, tarReader); err != nil {
				_ = outFile.Close()
				return err
			}
			if err := outFile.Chmod(fileMode); err != nil {
				_ = outFile.Close()
				return err
			}
			if err := outFile.Close(); err != nil {
				return err
			}
			if !header.ModTime.IsZero() {
				if err := os.Chtimes(filepath.Join(targetDir, relPath), header.ModTime, header.ModTime); err != nil {
					return err
				}
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("tar archive contains disallowed link entry: %q", header.Name)
		default:
			return fmt.Errorf("tar archive contains unsupported entry type %q for %q", header.Typeflag, header.Name)
		}
	}

	// Drain remaining gzip bytes and close to verify trailing CRC32/ISIZE checksums.
	if _, err := io.Copy(io.Discard, gzReader); err != nil {
		return fmt.Errorf("corrupt gzip stream: %w", err)
	}
	if err := gzReader.Close(); err != nil {
		return fmt.Errorf("failed to close gzip reader: %w", err)
	}
	// Reject trailing garbage or concatenated gzip members after the archive stream.
	if _, err := bufReader.ReadByte(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("corrupt gzip stream: unexpected trailing data after archive")
		}
		return fmt.Errorf("failed to verify end of gzip stream: %w", err)
	}

	return nil
}
