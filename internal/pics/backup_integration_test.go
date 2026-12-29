package pics

import (
	"archive/tar"
	"bytes"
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
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// testCtx is a shared context for all integration tests
var testCtx = context.Background()

// InMemoryS3Client is an in-memory S3 implementation for integration testing
type uploadedPart struct {
	data           []byte
	md5            [16]byte
	etag           string
	checksumSHA256 string
}

type inMemoryMultipartUpload struct {
	bucket       string
	key          string
	storageClass types.ObjectStorageClass
	metadata     map[string]string
	parts        map[int32]uploadedPart
}

type InMemoryS3Client struct {
	mu                sync.RWMutex
	buckets           map[string]map[string]*s3Object
	uploads           map[string]*inMemoryMultipartUpload
	nextUploadSeq     int
	completedUploads  int
	abortedUploads    int
}

type s3Object struct {
	data                 []byte
	etag                 string
	storageClass         types.ObjectStorageClass
	restoreHeader        string
	lastTier             types.Tier
	lastDays             int32
	metadata             map[string]string
	checksumSHA256       string
	serverSideEncryption types.ServerSideEncryption
}

// NewInMemoryS3Client creates a new in-memory S3 client
func NewInMemoryS3Client() *InMemoryS3Client {
	return &InMemoryS3Client{
		buckets: make(map[string]map[string]*s3Object),
		uploads: make(map[string]*inMemoryMultipartUpload),
	}
}

// PutObject stores an object in memory
func (c *InMemoryS3Client) PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if params.Bucket == nil || params.Key == nil {
		return nil, fmt.Errorf("bucket and key are required")
	}

	bucket := *params.Bucket
	key := *params.Key

	// Read body data
	data, err := io.ReadAll(params.Body)
	if err != nil {
		return nil, err
	}

	// Verify ChecksumSHA256 if supplied, mirroring S3 server-side validation.
	var checksumSHA256 string
	if params.ChecksumSHA256 != nil && *params.ChecksumSHA256 != "" {
		sum := sha256.Sum256(data)
		actual := base64.StdEncoding.EncodeToString(sum[:])
		if actual != *params.ChecksumSHA256 {
			return nil, fmt.Errorf("BadDigest: SHA-256 checksum mismatch (got %s, expected %s)", actual, *params.ChecksumSHA256)
		}
		checksumSHA256 = actual
	}

	// Calculate ETag (MD5 hash)
	hash := md5.Sum(data)
	etag := hex.EncodeToString(hash[:])

	// Copy and lowercase metadata keys to match S3 behaviour.
	metadata := make(map[string]string, len(params.Metadata))
	for k, v := range params.Metadata {
		metadata[strings.ToLower(k)] = v
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Create bucket if it doesn't exist
	if c.buckets[bucket] == nil {
		c.buckets[bucket] = make(map[string]*s3Object)
	}

	// Store object
	storageClass := types.ObjectStorageClassStandard
	if params.StorageClass != "" {
		storageClass = types.ObjectStorageClass(params.StorageClass)
	}
	c.buckets[bucket][key] = &s3Object{
		data:           data,
		etag:           etag,
		storageClass:   storageClass,
		metadata:       metadata,
		checksumSHA256: checksumSHA256,
	}

	etagWithQuotes := fmt.Sprintf("\"%s\"", etag)
	return &s3.PutObjectOutput{
		ETag: &etagWithQuotes,
	}, nil
}

// GetObject retrieves an object from memory
func (c *InMemoryS3Client) GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if params.Bucket == nil || params.Key == nil {
		return nil, fmt.Errorf("bucket and key are required")
	}

	bucket := *params.Bucket
	key := *params.Key

	c.mu.RLock()
	defer c.mu.RUnlock()

	bucketData, exists := c.buckets[bucket]
	if !exists {
		return nil, &types.NoSuchBucket{
			Message: stringPtr("bucket does not exist"),
		}
	}

	obj, exists := bucketData[key]
	if !exists {
		return nil, &types.NotFound{
			Message: stringPtr("key does not exist"),
		}
	}

	if isArchivedStorageClass(obj.storageClass) && parseRestoreHeader(&obj.restoreHeader) != archiveStateReady {
		return nil, &types.InvalidObjectState{
			Message: stringPtr("The operation is not valid for the object's storage class"),
		}
	}

	// Return a copy of the data
	dataCopy := make([]byte, len(obj.data))
	copy(dataCopy, obj.data)

	etagWithQuotes := fmt.Sprintf("\"%s\"", obj.etag)
	return &s3.GetObjectOutput{
		Body: io.NopCloser(bytes.NewReader(dataCopy)),
		ETag: &etagWithQuotes,
	}, nil
}

// HeadObject retrieves object metadata
func (c *InMemoryS3Client) HeadObject(ctx context.Context, params *s3.HeadObjectInput, optFns ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if params.Bucket == nil || params.Key == nil {
		return nil, fmt.Errorf("bucket and key are required")
	}

	bucket := *params.Bucket
	key := *params.Key

	c.mu.RLock()
	defer c.mu.RUnlock()

	bucketData, exists := c.buckets[bucket]
	if !exists {
		// For testing purposes, treat missing bucket same as missing object
		return nil, &types.NotFound{
			Message: stringPtr("key does not exist"),
		}
	}

	obj, exists := bucketData[key]
	if !exists {
		return nil, &types.NotFound{
			Message: stringPtr("key does not exist"),
		}
	}

	contentLength := int64(len(obj.data))
	etagWithQuotes := fmt.Sprintf("\"%s\"", obj.etag)
	var metaCopy map[string]string
	if len(obj.metadata) > 0 {
		metaCopy = make(map[string]string, len(obj.metadata))
		for k, v := range obj.metadata {
			metaCopy[k] = v
		}
	}
	out := &s3.HeadObjectOutput{
		ContentLength:        &contentLength,
		ETag:                 &etagWithQuotes,
		StorageClass:         types.StorageClass(obj.storageClass),
		Metadata:             metaCopy,
		ServerSideEncryption: obj.serverSideEncryption,
	}
	if obj.checksumSHA256 != "" {
		cs := obj.checksumSHA256
		out.ChecksumSHA256 = &cs
	}
	if obj.restoreHeader != "" {
		restoreCopy := obj.restoreHeader
		out.Restore = &restoreCopy
	}
	return out, nil
}

// RestoreObject initiates a Glacier / Deep Archive thaw in memory
func (c *InMemoryS3Client) RestoreObject(ctx context.Context, params *s3.RestoreObjectInput, optFns ...func(*s3.Options)) (*s3.RestoreObjectOutput, error) {
	if params.Bucket == nil || params.Key == nil {
		return nil, fmt.Errorf("bucket and key are required")
	}

	bucket := *params.Bucket
	key := *params.Key

	c.mu.Lock()
	defer c.mu.Unlock()

	bucketData, exists := c.buckets[bucket]
	if !exists {
		return nil, &types.NoSuchBucket{Message: stringPtr("bucket does not exist")}
	}
	obj, exists := bucketData[key]
	if !exists {
		return nil, &types.NotFound{Message: stringPtr("key does not exist")}
	}

	if obj.restoreHeader == `ongoing-request="true"` {
		return nil, &mockAPIError{code: "RestoreAlreadyInProgress"}
	}

	if params.RestoreRequest != nil {
		if params.RestoreRequest.Days != nil {
			obj.lastDays = *params.RestoreRequest.Days
		}
		if params.RestoreRequest.GlacierJobParameters != nil {
			obj.lastTier = params.RestoreRequest.GlacierJobParameters.Tier
		}
	}

	obj.restoreHeader = `ongoing-request="true"`
	return &s3.RestoreObjectOutput{}, nil
}

// ListObjectsV2 lists objects in a bucket
func (c *InMemoryS3Client) ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if params.Bucket == nil {
		return nil, fmt.Errorf("bucket is required")
	}

	bucket := *params.Bucket

	c.mu.RLock()
	defer c.mu.RUnlock()

	bucketData, exists := c.buckets[bucket]
	if !exists {
		return nil, &types.NoSuchBucket{
			Message: stringPtr("bucket does not exist"),
		}
	}

	// Collect all objects
	var objects []types.Object
	for key, obj := range bucketData {
		keyCopy := key
		etagWithQuotes := fmt.Sprintf("\"%s\"", obj.etag)
		size := int64(len(obj.data))
		objects = append(objects, types.Object{
			Key:          &keyCopy,
			ETag:         &etagWithQuotes,
			Size:         &size,
			StorageClass: obj.storageClass,
		})
	}

	keyCount := int32(len(objects))
	return &s3.ListObjectsV2Output{
		Contents: objects,
		KeyCount: &keyCount,
	}, nil
}

// Helper methods for tests

// GetObjectCount returns number of objects in a bucket
func (c *InMemoryS3Client) GetObjectCount(bucket string) int {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if bucketData, exists := c.buckets[bucket]; exists {
		return len(bucketData)
	}
	return 0
}

// GetObjectData retrieves object data directly
func (c *InMemoryS3Client) GetObjectData(bucket, key string) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	bucketData, exists := c.buckets[bucket]
	if !exists {
		return nil, fmt.Errorf("bucket does not exist")
	}

	obj, exists := bucketData[key]
	if !exists {
		return nil, fmt.Errorf("key does not exist")
	}

	// Return a copy
	dataCopy := make([]byte, len(obj.data))
	copy(dataCopy, obj.data)
	return dataCopy, nil
}

// SetStorageClass overrides an object's storage class for testing.
func (c *InMemoryS3Client) SetStorageClass(bucket, key string, sc types.ObjectStorageClass) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if bucketData, ok := c.buckets[bucket]; ok {
		if obj, ok := bucketData[key]; ok {
			obj.storageClass = sc
		}
	}
}

// SetRestoreHeader overrides an object's S3 Restore header for testing.
func (c *InMemoryS3Client) SetRestoreHeader(bucket, key, header string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if bucketData, ok := c.buckets[bucket]; ok {
		if obj, ok := bucketData[key]; ok {
			obj.restoreHeader = header
		}
	}
}

// CompleteThawAll marks all archived objects in bucket as thawed and ready for download.
func (c *InMemoryS3Client) CompleteThawAll(bucket string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	expiry := time.Now().In(time.FixedZone("GMT", 0)).Add(24 * time.Hour).Format(time.RFC1123)
	if bucketData, ok := c.buckets[bucket]; ok {
		for _, obj := range bucketData {
			if isArchivedStorageClass(obj.storageClass) {
				obj.restoreHeader = fmt.Sprintf(`ongoing-request="false", expiry-date="%s"`, expiry)
			}
		}
	}
}

// GetStorageClass returns the storage class recorded for an object.
func (c *InMemoryS3Client) GetStorageClass(bucket, key string) types.ObjectStorageClass {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if bucketData, ok := c.buckets[bucket]; ok {
		if obj, ok := bucketData[key]; ok {
			return obj.storageClass
		}
	}
	return ""
}

// GetLastRestoreRequest returns the tier and restore days from the most recent RestoreObject call.
func (c *InMemoryS3Client) GetLastRestoreRequest(bucket, key string) (types.Tier, int32) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if bucketData, ok := c.buckets[bucket]; ok {
		if obj, ok := bucketData[key]; ok {
			return obj.lastTier, obj.lastDays
		}
	}
	return "", 0
}

// Integration tests

func TestBackup_BackupDirectories(t *testing.T) {
	// Create test directory structure with multiple subdirectories
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")

	// Create first directory
	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(dir1, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}
	createTempTestFile(t, dir1, "photo1.jpg")
	createTempTestFile(t, dir1, "photo2.heic")

	// Create second directory
	dir2 := filepath.Join(sourceDir, "2023 12 December 25 christmas")
	if err := os.MkdirAll(dir2, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}
	createTempTestFile(t, dir2, "family.jpg")

	// Create videos and live videos in first directory
	videosDir := filepath.Join(dir1, "videos")
	if err := os.MkdirAll(videosDir, 0755); err != nil {
		t.Fatalf("Failed to create videos directory: %v", err)
	}
	createTempTestFile(t, videosDir, "video1.mov")

	liveVideosDir := filepath.Join(dir1, "live_videos")
	if err := os.MkdirAll(liveVideosDir, 0755); err != nil {
		t.Fatalf("Failed to create live_videos directory: %v", err)
	}
	createTempTestFile(t, liveVideosDir, "photo2.mov")

	// Create backup with in-memory client
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	// Backup all directories
	bucket := "test-bucket"
	err := backup.BackupDirectories(testCtx, sourceDir, bucket, 2, nil)

	if err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	// Verify both objects were created in S3
	if client.GetObjectCount(bucket) != 2 {
		t.Errorf("Expected 2 objects in bucket, got: %d", client.GetObjectCount(bucket))
	}

	// Verify specific keys exist
	expectedKey1 := "2023 06 June 15 vacation (2 images, 1 videos, 1 live videos).tar.gz"
	expectedKey2 := "2023 12 December 25 christmas (1 images, 0 videos, 0 live videos).tar.gz"

	if _, err := client.GetObjectData(bucket, expectedKey1); err != nil {
		t.Errorf("Expected to find %s in bucket", expectedKey1)
	}
	if sc := client.GetStorageClass(bucket, expectedKey1); sc != types.ObjectStorageClassDeepArchive {
		t.Errorf("Expected storage class %s, got %s", types.ObjectStorageClassDeepArchive, sc)
	}

	if _, err := client.GetObjectData(bucket, expectedKey2); err != nil {
		t.Errorf("Expected to find %s in bucket", expectedKey2)
	}
	if sc := client.GetStorageClass(bucket, expectedKey2); sc != types.ObjectStorageClassDeepArchive {
		t.Errorf("Expected storage class %s, got %s", types.ObjectStorageClassDeepArchive, sc)
	}
}

func TestBackup_RestoreDirectories(t *testing.T) {
	// Create backup with in-memory client
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"

	// Create and backup test directories
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "restored")

	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target directory: %v", err)
	}

	// Create test directory with files
	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(dir1, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}
	createTempTestFile(t, dir1, "photo1.jpg")
	createTempTestFile(t, dir1, "photo2.heic")

	// Backup the directory
	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	// Thaw and mark ready before restoring
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err != nil {
		t.Fatalf("ThawDirectories failed: %v", err)
	}
	client.CompleteThawAll(bucket)

	// Restore directories
	err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 1, nil)

	if err != nil {
		t.Fatalf("RestoreDirectories failed: %v", err)
	}

	// Verify restored directory exists
	restoredDir := filepath.Join(targetDir, "2023 06 June 15 vacation")
	if _, err := os.Stat(restoredDir); os.IsNotExist(err) {
		t.Errorf("Expected restored directory to exist at %s", restoredDir)
	}

	// Verify files were restored
	if _, err := os.Stat(filepath.Join(restoredDir, "photo1.jpg")); os.IsNotExist(err) {
		t.Error("Expected photo1.jpg to be restored")
	}

	if _, err := os.Stat(filepath.Join(restoredDir, "photo2.heic")); os.IsNotExist(err) {
		t.Error("Expected photo2.heic to be restored")
	}
}

func TestBackup_RestoreDirectories_WithFilter(t *testing.T) {
	// Create backup with in-memory client
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "restored")

	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target directory: %v", err)
	}

	// Create directories from different dates
	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	dir2 := filepath.Join(sourceDir, "2023 12 December 25 christmas")
	dir3 := filepath.Join(sourceDir, "2024 01 January 01 newyear")

	for _, dir := range []string{dir1, dir2, dir3} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("Failed to create directory: %v", err)
		}
		createTempTestFile(t, dir, "photo.jpg")
	}

	// Backup all directories
	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 2, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	// Restore only 2023 directories
	filter := RestoreFilter{
		FromYear: 2023,
		ToYear:   2023,
	}
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Filter: filter}, nil); err != nil {
		t.Fatalf("ThawDirectories failed: %v", err)
	}
	client.CompleteThawAll(bucket)
	err := backup.RestoreDirectories(testCtx, bucket, targetDir, filter, 1, nil)

	if err != nil {
		t.Fatalf("RestoreDirectories failed: %v", err)
	}

	// Verify only 2023 directories were restored
	if _, err := os.Stat(filepath.Join(targetDir, "2023 06 June 15 vacation")); os.IsNotExist(err) {
		t.Error("Expected 2023 06 June 15 vacation to be restored")
	}

	if _, err := os.Stat(filepath.Join(targetDir, "2023 12 December 25 christmas")); os.IsNotExist(err) {
		t.Error("Expected 2023 12 December 25 christmas to be restored")
	}

	if _, err := os.Stat(filepath.Join(targetDir, "2024 01 January 01 newyear")); !os.IsNotExist(err) {
		t.Error("Expected 2024 01 January 01 newyear NOT to be restored")
	}
}

func TestBackup_RoundTrip(t *testing.T) {
	// Full integration test: backup and restore
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "restored")

	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target directory: %v", err)
	}

	// Create test directory with images and videos
	testDir := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	createTempTestFile(t, testDir, "photo1.jpg")
	createTempTestFile(t, testDir, "photo2.heic")

	videosDir := filepath.Join(testDir, "videos")
	if err := os.MkdirAll(videosDir, 0755); err != nil {
		t.Fatalf("Failed to create videos directory: %v", err)
	}
	createTempTestFile(t, videosDir, "video1.mov")

	liveVideosDir := filepath.Join(testDir, "live_videos")
	if err := os.MkdirAll(liveVideosDir, 0755); err != nil {
		t.Fatalf("Failed to create live_videos directory: %v", err)
	}
	createTempTestFile(t, liveVideosDir, "photo2.mov")

	// Backup
	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	// Verify backup exists
	if client.GetObjectCount(bucket) != 1 {
		t.Fatalf("Expected 1 object in bucket, got: %d", client.GetObjectCount(bucket))
	}

	// Thaw and complete thaw before restoring
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err != nil {
		t.Fatalf("ThawDirectories failed: %v", err)
	}
	client.CompleteThawAll(bucket)

	// Restore
	if err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 1, nil); err != nil {
		t.Fatalf("RestoreDirectories failed: %v", err)
	}

	// Verify all files were restored correctly
	restoredDir := filepath.Join(targetDir, "2023 06 June 15 vacation")
	restoredVideosDir := filepath.Join(restoredDir, "videos")
	restoredLiveVideosDir := filepath.Join(restoredDir, "live_videos")

	files := []string{
		filepath.Join(restoredDir, "photo1.jpg"),
		filepath.Join(restoredDir, "photo2.heic"),
		filepath.Join(restoredVideosDir, "video1.mov"),
		filepath.Join(restoredLiveVideosDir, "photo2.mov"),
	}

	for _, file := range files {
		if _, err := os.Stat(file); os.IsNotExist(err) {
			t.Errorf("Expected file to be restored: %s", file)
		}
	}
}

func TestBackup_Deduplication(t *testing.T) {
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")

	// Create test directory
	testDir := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}
	createTempTestFile(t, testDir, "photo1.jpg")

	// First backup
	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("First backup failed: %v", err)
	}

	// Second backup (should skip due to matching hash)
	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("Second backup failed: %v", err)
	}

	// Should still have only 1 object
	if client.GetObjectCount(bucket) != 1 {
		t.Errorf("Expected 1 object after deduplication, got: %d", client.GetObjectCount(bucket))
	}
}

func TestBackup_RestoreChecksArchiveStatus(t *testing.T) {
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "restored")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target directory: %v", err)
	}

	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	dir2 := filepath.Join(sourceDir, "2024 01 January 01 newyear")
	for _, d := range []string{dir1, dir2} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatalf("Failed to create dir: %v", err)
		}
		createTempTestFile(t, d, "photo.jpg")
	}

	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 2, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	key1 := "2023 06 June 15 vacation (1 images, 0 videos, 0 live videos).tar.gz"
	key2 := "2024 01 January 01 newyear (1 images, 0 videos, 0 live videos).tar.gz"

	// Mark both objects as archived (one GLACIER, one DEEP_ARCHIVE)
	client.SetStorageClass(bucket, key1, types.ObjectStorageClassGlacier)
	client.SetStorageClass(bucket, key2, types.ObjectStorageClassDeepArchive)

	// 1. Both archived -> restore fails upfront and instructs user to run pics thaw
	err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 2, nil)
	if err == nil || !strings.Contains(err.Error(), "pics thaw") {
		t.Fatalf("Expected error instructing to run 'pics thaw', got: %v", err)
	}
	if entries, _ := os.ReadDir(targetDir); len(entries) != 0 {
		t.Errorf("Expected targetDir to remain empty before thaw, found %d entries", len(entries))
	}

	// 2. Mixed state: one thawing, one archived
	client.SetRestoreHeader(bucket, key1, `ongoing-request="true"`)
	err = backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 2, nil)
	if err == nil || !strings.Contains(err.Error(), "must be thawed first") || !strings.Contains(err.Error(), "still thawing") {
		t.Fatalf("Expected mixed archived/thawing error, got: %v", err)
	}

	// 3. Both thawing
	client.SetRestoreHeader(bucket, key2, `ongoing-request="true"`)
	err = backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 2, nil)
	if err == nil || !strings.Contains(err.Error(), "still thawing") {
		t.Fatalf("Expected still-thawing error, got: %v", err)
	}

	// 4. Thaw completed -> restore succeeds
	client.CompleteThawAll(bucket)
	if err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 2, nil); err != nil {
		t.Fatalf("RestoreDirectories failed after thaw completed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "2023 06 June 15 vacation", "photo.jpg")); err != nil {
		t.Error("Expected 2023 directory to be restored")
	}
	if _, err := os.Stat(filepath.Join(targetDir, "2024 01 January 01 newyear", "photo.jpg")); err != nil {
		t.Error("Expected 2024 directory to be restored")
	}

	// 5. Standard storage class object restores directly without thawing
	client.SetStorageClass(bucket, key2, types.ObjectStorageClassStandard)
	client.SetRestoreHeader(bucket, key2, "")
	stdTarget := filepath.Join(tmpDir, "std_restored")
	if err := os.MkdirAll(stdTarget, 0755); err != nil {
		t.Fatalf("Failed to create stdTarget: %v", err)
	}
	if err := backup.RestoreDirectories(testCtx, bucket, stdTarget, RestoreFilter{FromYear: 2024}, 1, nil); err != nil {
		t.Fatalf("Expected Standard object to restore directly without thawing, got: %v", err)
	}
}

type faultInjectingS3Client struct {
	*InMemoryS3Client
	listErr              error
	headErr              error
	restoreErr           error
	getErr               error
	getBodyErr           error
	onGet                func(key string)
	nilKeyObj            bool
	createMultipartErr   error
	emptyUploadID        bool
	uploadPartErrOnPart  int32
	uploadPartErr        error
	emptyPartETag        bool
	completeMultipartErr error
	abortMultipartErr    error
}

type failingReader struct {
	err error
}

func (f failingReader) Read([]byte) (int, error) {
	return 0, f.err
}

func (f *faultInjectingS3Client) GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if f.onGet != nil && params.Key != nil {
		f.onGet(*params.Key)
	}
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.getBodyErr != nil {
		return &s3.GetObjectOutput{
			Body: io.NopCloser(failingReader{err: f.getBodyErr}),
		}, nil
	}
	return f.InMemoryS3Client.GetObject(ctx, params, optFns...)
}

func (f *faultInjectingS3Client) ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out, err := f.InMemoryS3Client.ListObjectsV2(ctx, params, optFns...)
	if err != nil {
		return nil, err
	}
	if f.nilKeyObj {
		out.Contents = append(out.Contents, types.Object{Key: nil})
	}
	return out, nil
}

func (f *faultInjectingS3Client) HeadObject(ctx context.Context, params *s3.HeadObjectInput, optFns ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if f.headErr != nil {
		return nil, f.headErr
	}
	return f.InMemoryS3Client.HeadObject(ctx, params, optFns...)
}

func (f *faultInjectingS3Client) RestoreObject(ctx context.Context, params *s3.RestoreObjectInput, optFns ...func(*s3.Options)) (*s3.RestoreObjectOutput, error) {
	if f.restoreErr != nil {
		return nil, f.restoreErr
	}
	return f.InMemoryS3Client.RestoreObject(ctx, params, optFns...)
}

func (f *faultInjectingS3Client) CreateMultipartUpload(ctx context.Context, params *s3.CreateMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	if f.createMultipartErr != nil {
		return nil, f.createMultipartErr
	}
	if f.emptyUploadID {
		return &s3.CreateMultipartUploadOutput{}, nil
	}
	return f.InMemoryS3Client.CreateMultipartUpload(ctx, params, optFns...)
}

func (f *faultInjectingS3Client) UploadPart(ctx context.Context, params *s3.UploadPartInput, optFns ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	if f.uploadPartErr != nil && (f.uploadPartErrOnPart == 0 || (params.PartNumber != nil && *params.PartNumber == f.uploadPartErrOnPart)) {
		return nil, f.uploadPartErr
	}
	if f.emptyPartETag {
		return &s3.UploadPartOutput{}, nil
	}
	return f.InMemoryS3Client.UploadPart(ctx, params, optFns...)
}

func (f *faultInjectingS3Client) CompleteMultipartUpload(ctx context.Context, params *s3.CompleteMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	if f.completeMultipartErr != nil {
		return nil, f.completeMultipartErr
	}
	return f.InMemoryS3Client.CompleteMultipartUpload(ctx, params, optFns...)
}

func (f *faultInjectingS3Client) AbortMultipartUpload(ctx context.Context, params *s3.AbortMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	if f.abortMultipartErr != nil {
		return nil, f.abortMultipartErr
	}
	return f.InMemoryS3Client.AbortMultipartUpload(ctx, params, optFns...)
}

func TestBackup_RestoreArchiveCheckErrorPaths(t *testing.T) {
	baseClient := NewInMemoryS3Client()
	client := &faultInjectingS3Client{InMemoryS3Client: baseClient}
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "restored")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target dir: %v", err)
	}

	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(dir1, 0755); err != nil {
		t.Fatalf("Failed to create dir1: %v", err)
	}
	createTempTestFile(t, dir1, "photo.jpg")

	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	key := "2023 06 June 15 vacation (1 images, 0 videos, 0 live videos).tar.gz"
	client.SetStorageClass(bucket, key, types.ObjectStorageClassDeepArchive)

	// No matching objects returns nil cleanly
	if err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{FromYear: 2099}, 1, nil); err != nil {
		t.Errorf("Expected nil when no objects match filter, got: %v", err)
	}

	// Nil key object returned by ListObjectsV2 is skipped cleanly
	client.nilKeyObj = true
	if err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{FromYear: 2099}, 1, nil); err != nil {
		t.Errorf("Expected nil with skipped nil-key object, got: %v", err)
	}
	client.nilKeyObj = false

	// ListObjectsV2 error propagates
	client.listErr = fmt.Errorf("list access denied")
	if err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 1, nil); err == nil {
		t.Error("Expected error when ListObjectsV2 fails")
	}
	client.listErr = nil

	// HeadObject error propagates from archive status check
	client.headErr = fmt.Errorf("head access denied")
	if err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 1, nil); err == nil {
		t.Error("Expected error when HeadObject fails during archive check")
	}
	client.headErr = nil
}

func TestBackup_ThawDirectories(t *testing.T) {
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")

	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	dir2 := filepath.Join(sourceDir, "2024 02 February 10 ski")
	for _, d := range []string{dir1, dir2} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatalf("Failed to create dir: %v", err)
		}
		createTempTestFile(t, d, "photo.jpg")
	}

	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 2, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	key2023 := "2023 06 June 15 vacation (1 images, 0 videos, 0 live videos).tar.gz"
	key2024 := "2024 02 February 10 ski (1 images, 0 videos, 0 live videos).tar.gz"
	client.SetStorageClass(bucket, key2023, types.ObjectStorageClassDeepArchive)
	client.SetStorageClass(bucket, key2024, types.ObjectStorageClassDeepArchive)

	// Validation errors
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Tier: "invalid"}, nil); err == nil {
		t.Error("Expected error for invalid retrieval tier")
	}
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{RestoreDays: -1}, nil); err == nil {
		t.Error("Expected error for negative RestoreDays")
	}
	if math.MaxInt > math.MaxInt32 {
		overMax := int64(math.MaxInt32) + 1
		if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{RestoreDays: int(overMax)}, nil); err == nil {
			t.Error("Expected error for RestoreDays exceeding math.MaxInt32")
		}
	}
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Tier: ThawTierExpedited}, nil); err == nil {
		t.Error("Expected error for Expedited tier on DEEP_ARCHIVE object")
	}

	// No matching objects returns nil cleanly
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Filter: RestoreFilter{FromYear: 2099}}, nil); err != nil {
		t.Errorf("Expected nil when no objects match filter, got: %v", err)
	}

	// Default thaw on 2023 uses Bulk tier and 7 restore days
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Filter: RestoreFilter{FromYear: 2023, ToYear: 2023}}, nil); err != nil {
		t.Fatalf("ThawDirectories failed: %v", err)
	}
	tier, days := client.GetLastRestoreRequest(bucket, key2023)
	if tier != types.TierBulk || days != 7 {
		t.Errorf("Expected default Bulk tier and 7 days, got tier=%s days=%d", tier, days)
	}

	// Thawing all skips already-thawing 2023 and initiates 2024 with Standard/14d + progress events
	progressChan := make(chan ProgressEvent, 10)
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Tier: ThawTierStandard, RestoreDays: 14, MaxConcurrency: 2}, progressChan); err != nil {
		t.Fatalf("Expected Standard thaw to succeed, got: %v", err)
	}
	close(progressChan)
	var events []ProgressEvent
	for ev := range progressChan {
		events = append(events, ev)
	}
	if len(events) != 2 || events[0].Stage != "thawing" {
		t.Errorf("Expected 2 thawing progress events, got %+v", events)
	}
	tier, days = client.GetLastRestoreRequest(bucket, key2024)
	if tier != types.TierStandard || days != 14 {
		t.Errorf("Expected Standard tier and 14 days for 2024, got tier=%s days=%d", tier, days)
	}

	// Complete thaw -> ThawDirectories skips already-ready objects cleanly
	client.CompleteThawAll(bucket)
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err != nil {
		t.Fatalf("ThawDirectories on already-thawed objects failed: %v", err)
	}

	// Expedited succeeds on GLACIER (Flexible Retrieval)
	client.SetStorageClass(bucket, key2024, types.ObjectStorageClassGlacier)
	client.SetRestoreHeader(bucket, key2024, "")
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{Filter: RestoreFilter{FromYear: 2024}, Tier: ThawTierExpedited}, nil); err != nil {
		t.Fatalf("Expected Expedited thaw to succeed on GLACIER object, got: %v", err)
	}
}

func TestBackup_ThawErrorPaths(t *testing.T) {
	baseClient := NewInMemoryS3Client()
	client := &faultInjectingS3Client{InMemoryS3Client: baseClient}
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	dir1 := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(dir1, 0755); err != nil {
		t.Fatalf("Failed to create dir1: %v", err)
	}
	createTempTestFile(t, dir1, "photo.jpg")

	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}
	key := "2023 06 June 15 vacation (1 images, 0 videos, 0 live videos).tar.gz"
	client.SetStorageClass(bucket, key, types.ObjectStorageClassDeepArchive)

	// ListObjectsV2 error propagates
	client.listErr = fmt.Errorf("list access denied")
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err == nil {
		t.Error("Expected error from ThawDirectories when ListObjectsV2 fails")
	}
	client.listErr = nil

	// HeadObject error propagates
	client.headErr = fmt.Errorf("head access denied")
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err == nil {
		t.Error("Expected error from ThawDirectories when HeadObject fails")
	}
	client.headErr = nil

	// RestoreAlreadyInProgress race is idempotent, and full progress channel drops events without blocking
	client.restoreErr = &mockAPIError{code: "RestoreAlreadyInProgress"}
	unbuffered := make(chan ProgressEvent)
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, unbuffered); err != nil {
		t.Errorf("Expected RestoreAlreadyInProgress race to succeed idempotently, got: %v", err)
	}

	// Unexpected RestoreObject error fails ThawDirectories
	client.restoreErr = fmt.Errorf("restore throttled")
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err == nil {
		t.Error("Expected error from ThawDirectories when RestoreObject fails")
	}
	client.restoreErr = nil
}

func TestBackup_RestoreExpiredHeader(t *testing.T) {
	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "restored")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("Failed to create targetDir: %v", err)
	}

	dir := filepath.Join(sourceDir, "2023 06 June 15 vacation")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("Failed to create source dir: %v", err)
	}
	createTempTestFile(t, dir, "photo.jpg")

	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("BackupDirectories failed: %v", err)
	}

	key := "2023 06 June 15 vacation (1 images, 0 videos, 0 live videos).tar.gz"
	expired := time.Now().In(time.FixedZone("GMT", 0)).Add(-1 * time.Hour).Format(time.RFC1123)
	client.SetRestoreHeader(bucket, key, fmt.Sprintf(`ongoing-request="false", expiry-date="%s"`, expired))

	// Restore must treat the expired object as archived
	err := backup.RestoreDirectories(testCtx, bucket, targetDir, RestoreFilter{}, 1, nil)
	if err == nil || !strings.Contains(err.Error(), "pics thaw") {
		t.Fatalf("Expected error instructing to run 'pics thaw' for expired restore, got: %v", err)
	}

	// ThawDirectories must initiate a fresh restore request for the expired object
	if err := backup.ThawDirectories(testCtx, bucket, ThawOptions{}, nil); err != nil {
		t.Fatalf("ThawDirectories failed for expired object: %v", err)
	}
	tier, days := client.GetLastRestoreRequest(bucket, key)
	if tier != types.TierBulk || days != 7 {
		t.Errorf("Expected fresh Bulk/7d thaw request, got tier=%s days=%d", tier, days)
	}
}

func TestBackup_RestoreObjectAtomicStagingAndErrors(t *testing.T) {
	baseClient := NewInMemoryS3Client()
	client := &faultInjectingS3Client{InMemoryS3Client: baseClient}
	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	bucket := "test-bucket"
	dirName := "2023 06 June 15 vacation"
	key := dirName + " (1 images, 0 videos, 0 live videos).tar.gz"

	putArchive := func(t *testing.T, data []byte) {
		t.Helper()
		_, err := baseClient.PutObject(testCtx, &s3.PutObjectInput{
			Bucket: stringPtr(bucket),
			Key:    stringPtr(key),
			Body:   bytes.NewReader(data),
		})
		if err != nil {
			t.Fatalf("Failed to put test object: %v", err)
		}
	}

	t.Run("partial failure does not block subsequent retry", func(t *testing.T) {
		targetDir := filepath.Join(t.TempDir(), "restored")
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatalf("Failed to create targetDir: %v", err)
		}

		// Archive creates dirName/photo1.jpg then fails on disallowed symlink
		badArchive := buildTarGzBytes(t, []tarTestEntry{
			{header: &tar.Header{Name: dirName + "/", Typeflag: tar.TypeDir, Mode: 0o755}},
			{header: &tar.Header{Name: dirName + "/photo1.jpg", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("img")},
			{header: &tar.Header{Name: dirName + "/evil", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
		})
		putArchive(t, badArchive)

		if err := backup.restoreObject(testCtx, bucket, targetDir, key); err == nil {
			t.Fatal("Expected error for archive containing symlink")
		}

		// Neither targetPath nor any staging directory may remain
		entries, err := os.ReadDir(targetDir)
		if err != nil {
			t.Fatalf("Failed to read targetDir: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("Expected targetDir to be empty after failed restore, got %d entries", len(entries))
		}

		// Replace with valid archive and retry -> must succeed cleanly
		goodArchive := buildTarGzBytes(t, []tarTestEntry{
			{header: &tar.Header{Name: dirName + "/", Typeflag: tar.TypeDir, Mode: 0o755}},
			{header: &tar.Header{Name: dirName + "/photo1.jpg", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("img")},
		})
		putArchive(t, goodArchive)

		if err := backup.restoreObject(testCtx, bucket, targetDir, key); err != nil {
			t.Fatalf("Retry after failed restore should succeed, got: %v", err)
		}
		if _, err := os.Stat(filepath.Join(targetDir, dirName, "photo1.jpg")); err != nil {
			t.Errorf("Expected photo1.jpg to be restored on retry: %v", err)
		}

		// Restoring again when directory already exists returns error
		err = backup.restoreObject(testCtx, bucket, targetDir, key)
		if err == nil || !strings.Contains(err.Error(), "directory already exists") {
			t.Errorf("Expected 'directory already exists' error, got: %v", err)
		}
	})

	t.Run("invalid key and target validation errors", func(t *testing.T) {
		tmpDir := t.TempDir()
		if err := backup.restoreObject(testCtx, bucket, tmpDir, "../escape.tar.gz"); err == nil {
			t.Error("Expected error for unsafe key")
		}

		// Non-existent targetDir fails upfront before downloading
		if err := backup.restoreObject(testCtx, bucket, filepath.Join(tmpDir, "missing"), key); err == nil || !strings.Contains(err.Error(), "invalid target directory") {
			t.Errorf("Expected invalid target directory error, got: %v", err)
		}

		// Regular file as targetDir fails upfront before downloading
		regularFile := filepath.Join(tmpDir, "not_a_dir")
		if err := os.WriteFile(regularFile, []byte("x"), 0o644); err != nil {
			t.Fatalf("Failed to create regularFile: %v", err)
		}
		err := backup.restoreObject(testCtx, bucket, regularFile, key)
		if err == nil || !strings.Contains(err.Error(), "target path is not a directory") {
			t.Errorf("Expected non-directory target error, got: %v", err)
		}

		// Dangling symlink at targetPath is detected upfront by os.Lstat
		if runtime.GOOS != "windows" {
			symlinkTargetDir := filepath.Join(tmpDir, "symlink_target")
			if err := os.MkdirAll(symlinkTargetDir, 0o755); err != nil {
				t.Fatalf("Failed to create symlinkTargetDir: %v", err)
			}
			if err := os.Symlink(filepath.Join(tmpDir, "dangling_dest"), filepath.Join(symlinkTargetDir, dirName)); err != nil {
				t.Fatalf("Failed to create dangling symlink: %v", err)
			}
			err = backup.restoreObject(testCtx, bucket, symlinkTargetDir, key)
			if err == nil || !strings.Contains(err.Error(), "directory already exists") {
				t.Errorf("Expected directory already exists error for dangling symlink, got: %v", err)
			}
		}

		// Unreadable targetDir triggers EACCES on os.Lstat(targetPath)
		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			lockedDir := filepath.Join(tmpDir, "locked_dir")
			if err := os.MkdirAll(lockedDir, 0o755); err != nil {
				t.Fatalf("Failed to create lockedDir: %v", err)
			}
			if err := os.Chmod(lockedDir, 0o000); err != nil {
				t.Fatalf("Failed to chmod lockedDir: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o755) })
			err = backup.restoreObject(testCtx, bucket, lockedDir, key)
			if err == nil || !strings.Contains(err.Error(), "failed to inspect target directory") {
				t.Errorf("Expected stat inspection error, got: %v", err)
			}
		}
	})

	t.Run("download, body read, staging dir, missing/non-dir staged path, and rename errors", func(t *testing.T) {
		goodArchive := buildTarGzBytes(t, []tarTestEntry{
			{header: &tar.Header{Name: dirName + "/", Typeflag: tar.TypeDir, Mode: 0o755}},
			{header: &tar.Header{Name: dirName + "/photo1.jpg", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("img")},
		})
		putArchive(t, goodArchive)

		targetDir := filepath.Join(t.TempDir(), "restored")
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatalf("Failed to create targetDir: %v", err)
		}

		// GetObject error
		client.getErr = errors.New("network timeout")
		if err := backup.restoreObject(testCtx, bucket, targetDir, key); err == nil {
			t.Error("Expected error when GetObject fails")
		}
		client.getErr = nil

		// Body read error during io.Copy
		client.getBodyErr = errors.New("stream interrupted")
		if err := backup.restoreObject(testCtx, bucket, targetDir, key); err == nil {
			t.Error("Expected error when reading S3 object body fails")
		}
		client.getBodyErr = nil

		// targetDir removed concurrently during download causes os.MkdirTemp for staging dir to fail
		ephemeralTarget := filepath.Join(t.TempDir(), "ephemeral")
		if err := os.MkdirAll(ephemeralTarget, 0o755); err != nil {
			t.Fatalf("Failed to create ephemeralTarget: %v", err)
		}
		client.onGet = func(string) {
			_ = os.RemoveAll(ephemeralTarget)
		}
		if err := backup.restoreObject(testCtx, bucket, ephemeralTarget, key); err == nil || !strings.Contains(err.Error(), "failed to create restore staging directory") {
			t.Errorf("Expected error when staging directory creation fails, got: %v", err)
		}
		client.onGet = nil

		// Archive missing expected dirName
		wrongDirArchive := buildTarGzBytes(t, []tarTestEntry{
			{header: &tar.Header{Name: "other-dir/", Typeflag: tar.TypeDir, Mode: 0o755}},
			{header: &tar.Header{Name: "other-dir/photo1.jpg", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("img")},
		})
		putArchive(t, wrongDirArchive)
		if err := backup.restoreObject(testCtx, bucket, targetDir, key); err == nil || !strings.Contains(err.Error(), "expected directory") {
			t.Errorf("Expected missing expected directory error, got: %v", err)
		}

		// Archive where dirName is a regular file instead of directory
		fileNotDirArchive := buildTarGzBytes(t, []tarTestEntry{
			{header: &tar.Header{Name: dirName, Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("not a dir")},
		})
		putArchive(t, fileNotDirArchive)
		if err := backup.restoreObject(testCtx, bucket, targetDir, key); err == nil || !strings.Contains(err.Error(), "is not a directory") {
			t.Errorf("Expected 'is not a directory' error, got: %v", err)
		}

		// Concurrent creation of non-empty targetPath during download causes os.Rename to fail
		putArchive(t, goodArchive)
		targetPath := filepath.Join(targetDir, dirName)
		client.onGet = func(string) {
			_ = os.MkdirAll(targetPath, 0o755)
			_ = os.WriteFile(filepath.Join(targetPath, "existing.jpg"), []byte("x"), 0o644)
		}
		err := backup.restoreObject(testCtx, bucket, targetDir, key)
		client.onGet = nil
		if err == nil || !strings.Contains(err.Error(), "failed to move restored directory into place") {
			t.Errorf("Expected rename failure error, got: %v", err)
		}
	})

	t.Run("restore directory containing parentheses and RestoreDirectories targetDir validation", func(t *testing.T) {
		parenDir := "2023 06 June 15 Rome (Day 1)"
		parenKey := parenDir + " (10 images, 0 videos, 0 live videos).tar.gz"
		parenArchive := buildTarGzBytes(t, []tarTestEntry{
			{header: &tar.Header{Name: parenDir + "/", Typeflag: tar.TypeDir, Mode: 0o755}},
			{header: &tar.Header{Name: parenDir + "/photo1.jpg", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("rome")},
		})
		_, err := client.PutObject(testCtx, &s3.PutObjectInput{
			Bucket: &bucket,
			Key:    &parenKey,
			Body:   bytes.NewReader(parenArchive),
		})
		if err != nil {
			t.Fatalf("PutObject failed: %v", err)
		}

		// RestoreDirectories rejects missing targetDir before downloading
		missingDir := filepath.Join(t.TempDir(), "missing")
		if err := backup.RestoreDirectories(testCtx, bucket, missingDir, RestoreFilter{}, 1, nil); err == nil || !strings.Contains(err.Error(), "invalid target directory") {
			t.Errorf("Expected upfront targetDir error from RestoreDirectories, got: %v", err)
		}

		targetDir := filepath.Join(t.TempDir(), "restored_paren")
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatalf("Failed to create targetDir: %v", err)
		}
		if err := backup.restoreObject(testCtx, bucket, targetDir, parenKey); err != nil {
			t.Fatalf("Expected restore of parenthesised directory to succeed, got: %v", err)
		}
		if _, err := os.Stat(filepath.Join(targetDir, parenDir, "photo1.jpg")); err != nil {
			t.Errorf("Expected restored photo in parenthesised directory: %v", err)
		}
	})
}

// SetObjectETag overrides the stored ETag for simulating multipart or KMS ETags in tests.
func (c *InMemoryS3Client) SetObjectETag(bucket, key, etag string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.buckets[bucket]; ok {
		if obj, ok := b[key]; ok {
			obj.etag = etag
		}
	}
}

// SetObjectMetadata replaces an object's user metadata in tests.
func (c *InMemoryS3Client) SetObjectMetadata(bucket, key string, metadata map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.buckets[bucket]; ok {
		if obj, ok := b[key]; ok {
			obj.metadata = metadata
		}
	}
}

// SetServerSideEncryption sets an object's SSE algorithm in tests.
func (c *InMemoryS3Client) SetServerSideEncryption(bucket, key string, sse types.ServerSideEncryption) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.buckets[bucket]; ok {
		if obj, ok := b[key]; ok {
			obj.serverSideEncryption = sse
		}
	}
}

func TestBackup_Deduplication_SHA256AndLegacyETag(t *testing.T) {
	const bucket = "test-bucket"
	const dirName = "2023 06 June 15 vacation"
	const key = "2023 06 June 15 vacation (1 images, 0 videos, 0 live videos).tar.gz"

	setupDir := func(t *testing.T, content string) string {
		t.Helper()
		sourceDir := filepath.Join(t.TempDir(), "source")
		testDir := filepath.Join(sourceDir, dirName)
		if err := os.MkdirAll(testDir, 0o755); err != nil {
			t.Fatalf("Failed to create test directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(testDir, "photo1.jpg"), []byte(content), 0o644); err != nil {
			t.Fatalf("Failed to write photo: %v", err)
		}
		// Pin modification time so tar headers remain deterministic across runs.
		fixed := time.Date(2023, 6, 15, 12, 0, 0, 0, time.UTC)
		_ = os.Chtimes(filepath.Join(testDir, "photo1.jpg"), fixed, fixed)
		_ = os.Chtimes(testDir, fixed, fixed)
		return sourceDir
	}

	t.Run("skips upload when pics-sha256 matches despite multipart ETag and SSE-KMS", func(t *testing.T) {
		client := NewInMemoryS3Client()
		backup := &s3Backup{client: client, extensions: NewExtensions()}
		sourceDir := setupDir(t, "same-photo-bytes")

		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
			t.Fatalf("First backup failed: %v", err)
		}

		// Confirm PutObject recorded pics-sha256 metadata and native ChecksumSHA256.
		head, err := client.HeadObject(testCtx, &s3.HeadObjectInput{Bucket: stringPtr(bucket), Key: stringPtr(key)})
		if err != nil {
			t.Fatalf("HeadObject failed: %v", err)
		}
		if head.Metadata[metadataSHA256Key] == "" {
			t.Fatal("Expected pics-sha256 metadata to be stored on PutObject")
		}
		if head.ChecksumSHA256 == nil || *head.ChecksumSHA256 == "" {
			t.Fatal("Expected ChecksumSHA256 to be stored on PutObject")
		}

		// Simulate an S3 multipart ETag and SSE-KMS encryption on the remote object.
		client.SetObjectETag(bucket, key, "0123456789abcdef0123456789abcdef-4")
		client.SetServerSideEncryption(bucket, key, types.ServerSideEncryptionAwsKms)

		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
			t.Fatalf("Expected deduplication skip via pics-sha256, got: %v", err)
		}
	})

	t.Run("fails with hash mismatch when content changes under same key", func(t *testing.T) {
		client := NewInMemoryS3Client()
		backup := &s3Backup{client: client, extensions: NewExtensions()}
		sourceDir := setupDir(t, "version-one")

		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
			t.Fatalf("First backup failed: %v", err)
		}

		sourceDir2 := setupDir(t, "version-two-different")
		err := backup.BackupDirectories(testCtx, sourceDir2, bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
			t.Fatalf("Expected hash mismatch error, got: %v", err)
		}
	})

	t.Run("falls back to legacy single-part MD5 ETag when metadata is absent", func(t *testing.T) {
		client := NewInMemoryS3Client()
		backup := &s3Backup{client: client, extensions: NewExtensions()}
		sourceDir := setupDir(t, "legacy-object")

		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
			t.Fatalf("First backup failed: %v", err)
		}
		// Strip metadata to mimic an object uploaded before pics-sha256 existed.
		client.SetObjectMetadata(bucket, key, nil)

		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
			t.Fatalf("Expected legacy MD5 ETag match to skip, got: %v", err)
		}

		// Changing local bytes should trigger legacy MD5 mismatch.
		sourceDir2 := setupDir(t, "legacy-object-modified")
		err := backup.BackupDirectories(testCtx, sourceDir2, bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
			t.Fatalf("Expected legacy MD5 hash mismatch, got: %v", err)
		}
	})

	t.Run("rejects unverifiable legacy multipart or KMS object without metadata", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			etag string
			sse  types.ServerSideEncryption
		}{
			{"multipart ETag", "0123456789abcdef0123456789abcdef-8", ""},
			{"SSE-KMS object", "0123456789abcdef0123456789abcdef", types.ServerSideEncryptionAwsKms},
			{"SSE-KMS DSSE object", "0123456789abcdef0123456789abcdef", types.ServerSideEncryptionAwsKmsDsse},
		} {
			t.Run(tc.name, func(t *testing.T) {
				client := NewInMemoryS3Client()
				backup := &s3Backup{client: client, extensions: NewExtensions()}
				sourceDir := setupDir(t, "legacy-unverifiable")

				if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
					t.Fatalf("First backup failed: %v", err)
				}
				client.SetObjectMetadata(bucket, key, nil)
				client.SetObjectETag(bucket, key, tc.etag)
				client.SetServerSideEncryption(bucket, key, tc.sse)

				err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil)
				if err == nil || !strings.Contains(err.Error(), "cannot verify existing S3 object") {
					t.Fatalf("Expected unverifiable ETag error for %s, got: %v", tc.name, err)
				}
			})
		}
	})
}

// CreateMultipartUpload starts an in-memory multipart upload.
func (c *InMemoryS3Client) CreateMultipartUpload(ctx context.Context, params *s3.CreateMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	if params.Bucket == nil || params.Key == nil {
		return nil, fmt.Errorf("bucket and key are required")
	}
	metadata := make(map[string]string, len(params.Metadata))
	for k, v := range params.Metadata {
		metadata[strings.ToLower(k)] = v
	}
	storageClass := types.ObjectStorageClassStandard
	if params.StorageClass != "" {
		storageClass = types.ObjectStorageClass(params.StorageClass)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextUploadSeq++
	uploadID := fmt.Sprintf("upload-%d", c.nextUploadSeq)
	c.uploads[uploadID] = &inMemoryMultipartUpload{
		bucket:       *params.Bucket,
		key:          *params.Key,
		storageClass: storageClass,
		metadata:     metadata,
		parts:        make(map[int32]uploadedPart),
	}
	return &s3.CreateMultipartUploadOutput{UploadId: &uploadID}, nil
}

// UploadPart stores a part of an in-memory multipart upload and validates per-part SHA-256.
func (c *InMemoryS3Client) UploadPart(ctx context.Context, params *s3.UploadPartInput, optFns ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	if params.UploadId == nil || params.PartNumber == nil {
		return nil, fmt.Errorf("upload ID and part number are required")
	}
	data, err := io.ReadAll(params.Body)
	if err != nil {
		return nil, err
	}
	var partChecksum string
	if params.ChecksumSHA256 != nil && *params.ChecksumSHA256 != "" {
		sum := sha256.Sum256(data)
		actual := base64.StdEncoding.EncodeToString(sum[:])
		if actual != *params.ChecksumSHA256 {
			return nil, fmt.Errorf("BadDigest: part %d SHA-256 mismatch", *params.PartNumber)
		}
		partChecksum = actual
	}
	partMD5 := md5.Sum(data)
	etag := hex.EncodeToString(partMD5[:])
	quotedETag := fmt.Sprintf("%q", etag)

	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.uploads[*params.UploadId]
	if !ok {
		return nil, fmt.Errorf("NoSuchUpload: %s", *params.UploadId)
	}
	u.parts[*params.PartNumber] = uploadedPart{
		data:           data,
		md5:            partMD5,
		etag:           quotedETag,
		checksumSHA256: partChecksum,
	}
	return &s3.UploadPartOutput{ETag: &quotedETag}, nil
}

// CompleteMultipartUpload assembles uploaded parts and generates an S3-style multipart ETag.
func (c *InMemoryS3Client) CompleteMultipartUpload(ctx context.Context, params *s3.CompleteMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	if params.UploadId == nil || params.MultipartUpload == nil {
		return nil, fmt.Errorf("upload ID and multipart parts are required")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.uploads[*params.UploadId]
	if !ok {
		return nil, fmt.Errorf("NoSuchUpload: %s", *params.UploadId)
	}

	if len(params.MultipartUpload.Parts) == 0 {
		return nil, fmt.Errorf("MalformedXML: multipart upload requires at least one part")
	}

	var combined bytes.Buffer
	md5Concat := md5.New()
	var prevPartNumber int32
	for _, cp := range params.MultipartUpload.Parts {
		if cp.PartNumber == nil {
			return nil, fmt.Errorf("missing part number")
		}
		if *cp.PartNumber <= prevPartNumber {
			return nil, fmt.Errorf("InvalidPartOrder: part %d must follow part %d", *cp.PartNumber, prevPartNumber)
		}
		prevPartNumber = *cp.PartNumber
		part, exists := u.parts[*cp.PartNumber]
		if !exists {
			return nil, fmt.Errorf("InvalidPart: part %d not found", *cp.PartNumber)
		}
		if cp.ETag == nil || *cp.ETag != part.etag {
			return nil, fmt.Errorf("InvalidPart: part %d ETag mismatch", *cp.PartNumber)
		}
		if part.checksumSHA256 != "" && (cp.ChecksumSHA256 == nil || *cp.ChecksumSHA256 != part.checksumSHA256) {
			return nil, fmt.Errorf("InvalidPart: part %d ChecksumSHA256 mismatch", *cp.PartNumber)
		}
		combined.Write(part.data)
		_, _ = md5Concat.Write(part.md5[:])
	}

	multipartETag := fmt.Sprintf("%s-%d", hex.EncodeToString(md5Concat.Sum(nil)), len(params.MultipartUpload.Parts))
	if c.buckets[u.bucket] == nil {
		c.buckets[u.bucket] = make(map[string]*s3Object)
	}
	c.buckets[u.bucket][u.key] = &s3Object{
		data:         combined.Bytes(),
		etag:         multipartETag,
		storageClass: u.storageClass,
		metadata:     u.metadata,
	}
	delete(c.uploads, *params.UploadId)
	c.completedUploads++

	quoted := fmt.Sprintf("%q", multipartETag)
	return &s3.CompleteMultipartUploadOutput{ETag: &quoted}, nil
}

// AbortMultipartUpload removes an in-flight multipart upload.
func (c *InMemoryS3Client) AbortMultipartUpload(ctx context.Context, params *s3.AbortMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	if params.UploadId == nil {
		return nil, fmt.Errorf("upload ID is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.uploads, *params.UploadId)
	c.abortedUploads++
	return &s3.AbortMultipartUploadOutput{}, nil
}

func TestBackup_MultipartUpload_RoundTripAndDeduplication(t *testing.T) {
	const bucket = "test-bucket"
	const dirName = "2024 07 July 20 holiday"
	const key = "2024 07 July 20 holiday (1 images, 0 videos, 0 live videos).tar.gz"

	client := NewInMemoryS3Client()
	backup := &s3Backup{
		client:             client,
		extensions:         NewExtensions(),
		multipartThreshold: 1024, // 1 KiB threshold to force multipart in unit test
		multipartPartSize:  1024, // 1 KiB parts to exercise multiple parts + short final part
	}

	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	testDir := filepath.Join(sourceDir, dirName)
	if err := os.MkdirAll(testDir, 0o755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Write incompressible deterministic bytes so the gzipped archive exceeds 4 KiB (4+ parts).
	payload := make([]byte, 4096)
	var state uint64 = 0x9e3779b97f4a7c15
	for i := range payload {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		payload[i] = byte(state)
	}
	photoPath := filepath.Join(testDir, "big.jpg")
	if err := os.WriteFile(photoPath, payload, 0o644); err != nil {
		t.Fatalf("Failed to write photo: %v", err)
	}

	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("Multipart backup failed: %v", err)
	}

	if client.completedUploads != 1 {
		t.Fatalf("Expected 1 completed multipart upload, got %d", client.completedUploads)
	}
	if len(client.uploads) != 0 {
		t.Fatalf("Expected 0 active uploads remaining, got %d", len(client.uploads))
	}

	head, err := client.HeadObject(testCtx, &s3.HeadObjectInput{Bucket: stringPtr(bucket), Key: stringPtr(key)})
	if err != nil {
		t.Fatalf("HeadObject failed: %v", err)
	}
	if head.StorageClass != types.StorageClassDeepArchive {
		t.Errorf("Expected DEEP_ARCHIVE storage class, got %q", head.StorageClass)
	}
	if head.ETag == nil || !strings.Contains(*head.ETag, "-") {
		t.Errorf("Expected multipart ETag with part count suffix, got %v", head.ETag)
	}
	if head.Metadata[metadataSHA256Key] == "" {
		t.Error("Expected pics-sha256 metadata on multipart object")
	}

	// Re-running backup must skip cleanly via pics-sha256 despite the multipart ETag.
	if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 1, nil); err != nil {
		t.Fatalf("Second backup against multipart object failed: %v", err)
	}
	if client.completedUploads != 1 {
		t.Errorf("Expected deduplication skip without a second multipart upload, got %d", client.completedUploads)
	}

	// Mark object thawed and restore to verify byte-for-byte archive integrity.
	futureExpiry := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC1123)
	client.SetRestoreHeader(bucket, key, fmt.Sprintf(`ongoing-request="false", expiry-date="%s"`, futureExpiry))
	restoreDir := filepath.Join(tmpDir, "restored")
	if err := os.MkdirAll(restoreDir, 0o755); err != nil {
		t.Fatalf("Failed to create restore dir: %v", err)
	}
	if err := backup.RestoreDirectories(testCtx, bucket, restoreDir, RestoreFilter{}, 1, nil); err != nil {
		t.Fatalf("RestoreDirectories failed: %v", err)
	}
	restoredBytes, err := os.ReadFile(filepath.Join(restoreDir, dirName, "big.jpg"))
	if err != nil {
		t.Fatalf("Failed to read restored file: %v", err)
	}
	if !bytes.Equal(restoredBytes, payload) {
		t.Error("Restored multipart archive content does not match original payload")
	}

	// Verify exact multiple of part size exits cleanly on io.EOF without uploading an empty trailing part.
	exactPath := filepath.Join(tmpDir, "exact.tar.gz")
	exactBytes := bytes.Repeat([]byte("Z"), 2048)
	if err := os.WriteFile(exactPath, exactBytes, 0o644); err != nil {
		t.Fatalf("Failed to write exact-multiple file: %v", err)
	}
	exactChecksums, err := backup.calculateArchiveChecksums(exactPath)
	if err != nil {
		t.Fatalf("calculateArchiveChecksums failed: %v", err)
	}
	if err := backup.uploadToS3(testCtx, exactPath, bucket, "exact.tar.gz", exactChecksums); err != nil {
		t.Fatalf("Exact-multiple multipart upload failed: %v", err)
	}
	exactHead, err := client.HeadObject(testCtx, &s3.HeadObjectInput{Bucket: stringPtr(bucket), Key: stringPtr("exact.tar.gz")})
	if err != nil {
		t.Fatalf("HeadObject exact.tar.gz failed: %v", err)
	}
	if exactHead.ETag == nil || !strings.HasSuffix(*exactHead.ETag, `-2"`) {
		t.Errorf("Expected 2-part ETag for 2048-byte file with 1024-byte parts, got %v", exactHead.ETag)
	}
}

func TestBackup_MultipartUpload_ErrorAndAbortPaths(t *testing.T) {
	const bucket = "test-bucket"
	const dirName = "2024 08 August 01 trip"

	makeSource := func(t *testing.T) string {
		t.Helper()
		sourceDir := filepath.Join(t.TempDir(), "source")
		testDir := filepath.Join(sourceDir, dirName)
		if err := os.MkdirAll(testDir, 0o755); err != nil {
			t.Fatalf("Failed to create test directory: %v", err)
		}
		payload := make([]byte, 4096)
		var state uint64 = 0x123456789abcdef0
		for i := range payload {
			state ^= state << 13
			state ^= state >> 7
			state ^= state << 17
			payload[i] = byte(state)
		}
		if err := os.WriteFile(filepath.Join(testDir, "big.jpg"), payload, 0o644); err != nil {
			t.Fatalf("Failed to write photo: %v", err)
		}
		return sourceDir
	}

	t.Run("CreateMultipartUpload error propagates", func(t *testing.T) {
		base := NewInMemoryS3Client()
		client := &faultInjectingS3Client{InMemoryS3Client: base, createMultipartErr: errors.New("access denied")}
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		err := backup.BackupDirectories(testCtx, makeSource(t), bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "initiate multipart upload") {
			t.Fatalf("Expected create multipart error, got: %v", err)
		}
	})

	t.Run("empty upload ID fails closed", func(t *testing.T) {
		base := NewInMemoryS3Client()
		client := &faultInjectingS3Client{InMemoryS3Client: base, emptyUploadID: true}
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		err := backup.BackupDirectories(testCtx, makeSource(t), bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "empty upload ID") {
			t.Fatalf("Expected empty upload ID error, got: %v", err)
		}
	})

	t.Run("UploadPart error aborts multipart upload", func(t *testing.T) {
		base := NewInMemoryS3Client()
		client := &faultInjectingS3Client{
			InMemoryS3Client:    base,
			uploadPartErrOnPart: 2,
			uploadPartErr:       errors.New("transient part failure"),
		}
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		err := backup.BackupDirectories(testCtx, makeSource(t), bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "upload part 2") {
			t.Fatalf("Expected upload part 2 error, got: %v", err)
		}
		if base.abortedUploads != 1 || len(base.uploads) != 0 {
			t.Errorf("Expected 1 aborted upload and 0 remaining, got aborted=%d remaining=%d", base.abortedUploads, len(base.uploads))
		}
	})

	t.Run("empty part ETag aborts multipart upload", func(t *testing.T) {
		base := NewInMemoryS3Client()
		client := &faultInjectingS3Client{InMemoryS3Client: base, emptyPartETag: true}
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		err := backup.BackupDirectories(testCtx, makeSource(t), bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "empty ETag") {
			t.Fatalf("Expected empty part ETag error, got: %v", err)
		}
		if base.abortedUploads != 1 {
			t.Errorf("Expected upload to be aborted, got aborted=%d", base.abortedUploads)
		}
	})

	t.Run("CompleteMultipartUpload error aborts multipart upload and tolerates abort error", func(t *testing.T) {
		base := NewInMemoryS3Client()
		client := &faultInjectingS3Client{
			InMemoryS3Client:     base,
			completeMultipartErr: errors.New("complete failed"),
			abortMultipartErr:    errors.New("abort also failed"),
		}
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		err := backup.BackupDirectories(testCtx, makeSource(t), bucket, 1, nil)
		if err == nil || !strings.Contains(err.Error(), "complete multipart upload") {
			t.Fatalf("Expected complete multipart error, got: %v", err)
		}
	})

	t.Run("context cancellation during part loop aborts upload cleanly", func(t *testing.T) {
		base := NewInMemoryS3Client()
		ctx, cancel := context.WithCancel(context.Background())
		backup := &s3Backup{client: base, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}

		// Write a temporary archive file and invoke uploadMultipartToS3 with a pre-cancelled context
		// after CreateMultipartUpload succeeds via a wrapper that cancels after initiation.
		archivePath := filepath.Join(t.TempDir(), "test.tar.gz")
		if err := os.WriteFile(archivePath, bytes.Repeat([]byte("a"), 3000), 0o644); err != nil {
			t.Fatalf("Failed to write archive: %v", err)
		}
		cs, err := backup.calculateArchiveChecksums(archivePath)
		if err != nil {
			t.Fatalf("calculateArchiveChecksums failed: %v", err)
		}
		cancelClient := &cancelAfterCreateS3Client{InMemoryS3Client: base, cancel: cancel}
		backup.client = cancelClient

		err = backup.uploadToS3(ctx, archivePath, bucket, "cancelled.tar.gz", cs)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Expected context.Canceled, got: %v", err)
		}
		if base.abortedUploads != 1 || len(base.uploads) != 0 {
			t.Errorf("Expected cancelled upload to be aborted via WithoutCancel, got aborted=%d remaining=%d", base.abortedUploads, len(base.uploads))
		}
	})
}

type cancelAfterCreateS3Client struct {
	*InMemoryS3Client
	cancel context.CancelFunc
}

func (c *cancelAfterCreateS3Client) CreateMultipartUpload(ctx context.Context, params *s3.CreateMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	out, err := c.InMemoryS3Client.CreateMultipartUpload(ctx, params, optFns...)
	c.cancel()
	return out, err
}

func TestBackup_MultipartUpload_ConcurrentWorkersAndGuardPaths(t *testing.T) {
	const bucket = "test-bucket"

	t.Run("concurrent multipart backup of multiple directories under race detector", func(t *testing.T) {
		client := NewInMemoryS3Client()
		backup := &s3Backup{
			client:             client,
			extensions:         NewExtensions(),
			multipartThreshold: 1024,
			multipartPartSize:  1024,
		}

		sourceDir := filepath.Join(t.TempDir(), "source")
		dirs := []string{
			"2024 01 January 01 alpha",
			"2024 02 February 02 beta",
			"2024 03 March 03 gamma",
			"2024 04 April 04 delta",
		}
		for idx, d := range dirs {
			p := filepath.Join(sourceDir, d)
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatalf("Failed to create dir %s: %v", d, err)
			}
			payload := make([]byte, 3072)
			state := uint64(0xdeadbeef + idx + 1)
			for i := range payload {
				state ^= state << 13
				state ^= state >> 7
				state ^= state << 17
				payload[i] = byte(state)
			}
			if err := os.WriteFile(filepath.Join(p, "photo.jpg"), payload, 0o644); err != nil {
				t.Fatalf("Failed to write photo in %s: %v", d, err)
			}
		}

		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 3, nil); err != nil {
			t.Fatalf("Concurrent multipart backup failed: %v", err)
		}
		if client.completedUploads != len(dirs) || len(client.uploads) != 0 {
			t.Fatalf("Expected %d completed uploads and 0 active, got completed=%d active=%d", len(dirs), client.completedUploads, len(client.uploads))
		}

		// Second run skips all 4 multipart archives cleanly via pics-sha256.
		if err := backup.BackupDirectories(testCtx, sourceDir, bucket, 3, nil); err != nil {
			t.Fatalf("Second concurrent backup failed: %v", err)
		}
		if client.completedUploads != len(dirs) {
			t.Errorf("Expected no re-uploads on deduplicated second run, got %d", client.completedUploads)
		}
	})

	t.Run("rejects empty archive before creating multipart upload", func(t *testing.T) {
		client := NewInMemoryS3Client()
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		f, err := os.Create(filepath.Join(t.TempDir(), "empty.tar.gz"))
		if err != nil {
			t.Fatalf("Failed to create empty file: %v", err)
		}
		defer f.Close()

		err = backup.uploadMultipartToS3(testCtx, f, 0, bucket, "empty.tar.gz", archiveChecksums{})
		if err == nil || !strings.Contains(err.Error(), "empty archive") {
			t.Fatalf("Expected empty archive error, got: %v", err)
		}
		if len(client.uploads) != 0 || client.abortedUploads != 0 {
			t.Errorf("Expected CreateMultipartUpload not to be called for empty file")
		}
	})

	t.Run("aborts multipart upload if file is truncated after checksum calculation", func(t *testing.T) {
		client := NewInMemoryS3Client()
		backup := &s3Backup{client: client, extensions: NewExtensions(), multipartThreshold: 1024, multipartPartSize: 1024}
		archivePath := filepath.Join(t.TempDir(), "truncated.tar.gz")
		if err := os.WriteFile(archivePath, bytes.Repeat([]byte("x"), 500), 0o644); err != nil {
			t.Fatalf("Failed to write file: %v", err)
		}
		f, err := os.Open(archivePath)
		if err != nil {
			t.Fatalf("Failed to open file: %v", err)
		}
		defer f.Close()

		// Claim fileSize=2048 even though the file on disk is only 500 bytes.
		err = backup.uploadMultipartToS3(testCtx, f, 2048, bucket, "truncated.tar.gz", archiveChecksums{size: 2048, sha256Hex: "abcd"})
		if err == nil || !strings.Contains(err.Error(), "archive truncated") {
			t.Fatalf("Expected archive truncated error, got: %v", err)
		}
		if client.abortedUploads != 1 || len(client.uploads) != 0 {
			t.Errorf("Expected truncated upload to be aborted cleanly, got aborted=%d active=%d", client.abortedUploads, len(client.uploads))
		}
	})
}
