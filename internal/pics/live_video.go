package pics

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/acm19/pics/internal/logger"
	"github.com/barasher/go-exiftool"
)

const (
	videosDirName         = "videos"
	liveVideosDirName     = "live_videos"
	exifContentIdentifier = "ContentIdentifier"
)

// mediaIdentity holds the metadata and filename stems used to pair a HEIC image with its live MOV video.
type mediaIdentity struct {
	contentID        string
	originalFileName string
	originalStem     string
	currentStem      string
	isTemp           bool
}

// liveVideoPairing holds the resolved 1:1 pairing between HEIC images and live MOV videos in a directory.
type liveVideoPairing struct {
	heicToLiveMov    map[string]string
	pairedRootMovs   map[string]bool
	untouchedOrphans map[string]bool
}

func fileStem(filePath string) string {
	base := filepath.Base(filePath)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func isTempRenameFile(filePath string) bool {
	return strings.HasPrefix(filepath.Base(filePath), tmpRenamePrefix)
}

// readMediaIdentities extracts ContentIdentifier and OriginalFileName metadata in a single exiftool batch
// for all provided paths, degrading gracefully when exiftool is nil or metadata is absent.
func readMediaIdentities(paths []string, et *exiftool.Exiftool) map[string]mediaIdentity {
	identities := make(map[string]mediaIdentity, len(paths))
	for _, p := range paths {
		identities[p] = mediaIdentity{
			currentStem: fileStem(p),
			isTemp:      isTempRenameFile(p),
		}
	}

	if et == nil || len(paths) == 0 {
		return identities
	}

	fileInfos := et.ExtractMetadata(paths...)
	for i, fi := range fileInfos {
		if fi.Err != nil {
			continue
		}
		path := fi.File
		if _, ok := identities[path]; !ok && i < len(paths) {
			path = paths[i]
		}
		id, ok := identities[path]
		if !ok {
			continue
		}

		if cid, err := fi.GetString(exifContentIdentifier); err == nil {
			id.contentID = strings.ToUpper(strings.TrimSpace(cid))
		}
		if orig, err := fi.GetString(ExifOriginalFileName); err == nil {
			orig = strings.TrimSpace(orig)
			if orig != "" {
				id.originalFileName = orig
				id.originalStem = fileStem(orig)
			}
		}
		identities[path] = id
	}

	return identities
}

// pairLiveVideos pairs HEIC files with companion MOV files and returns a map of heicPath -> movPath.
//
// Matching priority:
//  1. ContentIdentifier UUID (when present on both files).
//  2. OriginalFileName stem (when requireSameStemWhenNoUUID is false, enabling recovery after
//     partial/previous renames where current stems diverged). Ties prefer exact current-stem matches.
//  3. Current non-temporary filename stem (exact case first, then case-insensitive).
func pairLiveVideos(heicPaths, movPaths []string, et *exiftool.Exiftool, requireSameStemWhenNoUUID bool) map[string]string {
	if len(heicPaths) == 0 || len(movPaths) == 0 {
		return make(map[string]string)
	}

	allPaths := make([]string, 0, len(heicPaths)+len(movPaths))
	allPaths = append(allPaths, heicPaths...)
	allPaths = append(allPaths, movPaths...)
	identities := readMediaIdentities(allPaths, et)

	return pairLiveVideosFromIdentities(heicPaths, movPaths, identities, requireSameStemWhenNoUUID)
}

func pairLiveVideosFromIdentities(heicPaths, movPaths []string, identities map[string]mediaIdentity, requireSameStemWhenNoUUID bool) map[string]string {
	pairs := make(map[string]string)
	if len(heicPaths) == 0 || len(movPaths) == 0 {
		return pairs
	}

	sortedHEICs := append([]string(nil), heicPaths...)
	sortedMOVs := append([]string(nil), movPaths...)
	sort.Strings(sortedHEICs)
	sort.Strings(sortedMOVs)

	usedHEIC := make(map[string]bool, len(sortedHEICs))
	usedMOV := make(map[string]bool, len(sortedMOVs))

	// Tier 1: Match by ContentIdentifier UUID (case-insensitive)
	heicByContentID := make(map[string][]string)
	for _, h := range sortedHEICs {
		if cid := strings.ToUpper(identities[h].contentID); cid != "" {
			heicByContentID[cid] = append(heicByContentID[cid], h)
		}
	}
	for _, m := range sortedMOVs {
		movID := identities[m]
		if movID.contentID == "" {
			continue
		}
		if h, ok := selectBestHEICCandidate(heicByContentID[strings.ToUpper(movID.contentID)], usedHEIC, identities, movID); ok {
			pairs[h] = m
			usedHEIC[h] = true
			usedMOV[m] = true
		}
	}

	// Tier 2: Match by OriginalFileName metadata stem (used inside date directories for rename & crash recovery)
	if !requireSameStemWhenNoUUID {
		heicByOrigLower := make(map[string][]string)
		for _, h := range sortedHEICs {
			if usedHEIC[h] {
				continue
			}
			hid := identities[h]
			if hid.originalStem != "" {
				key := strings.ToLower(hid.originalStem)
				heicByOrigLower[key] = append(heicByOrigLower[key], h)
			} else if !hid.isTemp {
				key := strings.ToLower(hid.currentStem)
				heicByOrigLower[key] = append(heicByOrigLower[key], h)
			}
		}

		for _, m := range sortedMOVs {
			if usedMOV[m] {
				continue
			}
			movID := identities[m]
			lookupStem := movID.originalStem
			if lookupStem == "" && !movID.isTemp {
				lookupStem = movID.currentStem
			}
			if lookupStem == "" {
				continue
			}

			candidates := heicByOrigLower[strings.ToLower(lookupStem)]
			if h, ok := selectBestHEICCandidate(candidates, usedHEIC, identities, movID); ok {
				pairs[h] = m
				usedHEIC[h] = true
				usedMOV[m] = true
			}
		}
	}

	// Tier 3: Fallback to current non-temporary filename stem (exact match first, then case-insensitive)
	exactHEIC := make(map[string][]string)
	lowerHEIC := make(map[string][]string)
	for _, h := range sortedHEICs {
		if usedHEIC[h] {
			continue
		}
		hid := identities[h]
		if hid.isTemp {
			continue
		}
		exactHEIC[hid.currentStem] = append(exactHEIC[hid.currentStem], h)
		lowerKey := strings.ToLower(hid.currentStem)
		lowerHEIC[lowerKey] = append(lowerHEIC[lowerKey], h)
	}

	for _, m := range sortedMOVs {
		if usedMOV[m] {
			continue
		}
		movID := identities[m]
		if movID.isTemp {
			continue
		}
		if h, ok := firstCompatibleUnused(exactHEIC[movID.currentStem], usedHEIC, identities, movID); ok {
			pairs[h] = m
			usedHEIC[h] = true
			usedMOV[m] = true
			continue
		}
		if h, ok := firstCompatibleUnused(lowerHEIC[strings.ToLower(movID.currentStem)], usedHEIC, identities, movID); ok {
			pairs[h] = m
			usedHEIC[h] = true
			usedMOV[m] = true
		}
	}

	return pairs
}

// hasConflictingContentID reports whether both media identities carry non-empty,
// differing ContentIdentifier UUIDs (compared case-insensitively), meaning they
// cannot belong to the same Live Photo.
func hasConflictingContentID(a, b mediaIdentity) bool {
	return a.contentID != "" && b.contentID != "" && !strings.EqualFold(a.contentID, b.contentID)
}

func selectBestHEICCandidate(candidates []string, usedHEIC map[string]bool, identities map[string]mediaIdentity, movID mediaIdentity) (string, bool) {
	// Prefer exact current-stem match when neither file is a temporary rename file
	if !movID.isTemp {
		for _, h := range candidates {
			if usedHEIC[h] || hasConflictingContentID(identities[h], movID) {
				continue
			}
			hid := identities[h]
			if !hid.isTemp && hid.currentStem == movID.currentStem {
				return h, true
			}
		}
	}

	// Next prefer exact-case original stem match
	if movID.originalStem != "" {
		for _, h := range candidates {
			if usedHEIC[h] || hasConflictingContentID(identities[h], movID) {
				continue
			}
			if identities[h].originalStem == movID.originalStem {
				return h, true
			}
		}
	}

	return firstCompatibleUnused(candidates, usedHEIC, identities, movID)
}

func firstCompatibleUnused(candidates []string, used map[string]bool, identities map[string]mediaIdentity, movID mediaIdentity) (string, bool) {
	for _, c := range candidates {
		if used[c] || hasConflictingContentID(identities[c], movID) {
			continue
		}
		return c, true
	}
	return "", false
}

// discoverDirectoryLiveVideos scans a date directory and its live_videos subdirectory (if present),
// pairing existing live_videos/ files with root HEIC files first, then pairing root MOV files
// against any remaining unpaired HEIC files.
func discoverDirectoryLiveVideos(dir string, et *exiftool.Exiftool, ext Extensions) (*liveVideoPairing, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory: %w", err)
	}

	var rootHEICs, rootMOVs []string
	for _, entry := range entries {
		if entry.IsDir() || isHiddenFile(entry.Name()) {
			continue
		}
		filePath := filepath.Join(dir, entry.Name())
		if err := isValidFile(filePath); err != nil {
			continue
		}
		if ext.IsHEIC(filePath) {
			rootHEICs = append(rootHEICs, filePath)
		} else if ext.IsMOV(filePath) {
			rootMOVs = append(rootMOVs, filePath)
		}
	}

	pairing := &liveVideoPairing{
		heicToLiveMov:    make(map[string]string),
		pairedRootMovs:   make(map[string]bool),
		untouchedOrphans: make(map[string]bool),
	}

	// Step 1: Pair existing files in live_videos/ first so they take precedence over root MOVs
	liveVideosDir := filepath.Join(dir, liveVideosDirName)
	info, err := os.Stat(liveVideosDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to stat %s directory: %w", liveVideosDirName, err)
	}
	if err == nil && info.IsDir() {
		liveEntries, err := os.ReadDir(liveVideosDir)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s directory: %w", liveVideosDirName, err)
		}
		var existingLiveMOVs []string
		for _, entry := range liveEntries {
			if entry.IsDir() || isHiddenFile(entry.Name()) {
				continue
			}
			filePath := filepath.Join(liveVideosDir, entry.Name())
			if err := isValidFile(filePath); err != nil {
				logger.Warn("Skipping invalid file in live_videos", "file", filePath, "reason", err)
				continue
			}
			if ext.IsMOV(filePath) {
				existingLiveMOVs = append(existingLiveMOVs, filePath)
			}
		}

		pairedExisting := pairLiveVideos(rootHEICs, existingLiveMOVs, et, false)
		matchedExisting := make(map[string]bool, len(pairedExisting))
		for h, m := range pairedExisting {
			pairing.heicToLiveMov[h] = m
			matchedExisting[m] = true
		}

		for _, m := range existingLiveMOVs {
			if !matchedExisting[m] {
				logger.Warn("Orphaned live video has no matching HEIC file, leaving untouched", "file", m)
				pairing.untouchedOrphans[strings.ToLower(filepath.Base(m))] = true
			}
		}
	}

	// Step 2: Pair remaining unpaired root HEICs with root MOVs
	var unpairedHEICs []string
	for _, h := range rootHEICs {
		if _, paired := pairing.heicToLiveMov[h]; !paired {
			unpairedHEICs = append(unpairedHEICs, h)
		}
	}

	pairedRoot := pairLiveVideos(unpairedHEICs, rootMOVs, et, false)
	for h, m := range pairedRoot {
		pairing.heicToLiveMov[h] = m
		pairing.pairedRootMovs[m] = true
	}

	return pairing, nil
}

type liveVideoMove struct {
	srcPath   string
	finalPath string
}

func buildLiveVideoMoves(renamedImages []RenamedFile, pairing *liveVideoPairing, liveVideosDir string) ([]liveVideoMove, error) {
	var moves []liveVideoMove
	pairedLiveSrc := make(map[string]bool)
	cleanLiveDir := filepath.Clean(liveVideosDir)

	for _, rf := range renamedImages {
		liveSrc, ok := pairing.heicToLiveMov[rf.OldPath]
		if !ok {
			continue
		}
		newStem := fileStem(rf.NewPath)
		movExt := strings.ToLower(filepath.Ext(liveSrc))
		finalName := newStem + movExt

		if pairing.untouchedOrphans[strings.ToLower(finalName)] {
			return nil, fmt.Errorf("cannot rename live video %s to %s: target collides with orphaned file in %s", filepath.Base(liveSrc), finalName, liveVideosDir)
		}

		if filepath.Clean(filepath.Dir(liveSrc)) == cleanLiveDir {
			pairedLiveSrc[filepath.Base(liveSrc)] = true
		}

		moves = append(moves, liveVideoMove{
			srcPath:   liveSrc,
			finalPath: filepath.Join(liveVideosDir, finalName),
		})
	}

	if len(moves) == 0 {
		return nil, nil
	}

	// Verify liveVideosDir itself is not a non-directory and contains no colliding
	// non-paired entry (such as a 0-byte file, broken symlink, or subdirectory).
	info, err := os.Lstat(liveVideosDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to inspect %s: %w", liveVideosDir, err)
		}
		return moves, nil
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s exists and is not a directory", liveVideosDir)
	}

	existingEntries, err := os.ReadDir(liveVideosDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", liveVideosDir, err)
	}
	existingNonPaired := make(map[string]bool, len(existingEntries))
	for _, entry := range existingEntries {
		if !pairedLiveSrc[entry.Name()] {
			existingNonPaired[strings.ToLower(entry.Name())] = true
		}
	}
	for _, mv := range moves {
		finalName := filepath.Base(mv.finalPath)
		if existingNonPaired[strings.ToLower(finalName)] {
			return nil, fmt.Errorf("cannot rename live video %s to %s: target collides with existing entry in %s", filepath.Base(mv.srcPath), finalName, liveVideosDir)
		}
	}

	return moves, nil
}

// renameImagesAndLiveVideos renames all images in dir sequentially and moves/renames each paired
// live MOV video into dir/live_videos/ with the exact filename stem assigned to its HEIC photo.
func renameImagesAndLiveVideos(
	dir string,
	baseName string,
	fileRenamer FileRenamer,
	exifWriter ExifWriter,
	et *exiftool.Exiftool,
	ext Extensions,
	pairing *liveVideoPairing,
	progressChan chan<- ProgressEvent,
) error {
	var err error
	if pairing == nil {
		pairing, err = discoverDirectoryLiveVideos(dir, et, ext)
		if err != nil {
			return err
		}
	}

	liveVideosDir := filepath.Join(dir, liveVideosDirName)
	var moves []liveVideoMove
	renamedImages, err := fileRenamer.renameFilesWithValidation(dir, baseName, ext.IsImage, func(planned []RenamedFile) error {
		var buildErr error
		moves, buildErr = buildLiveVideoMoves(planned, pairing, liveVideosDir)
		return buildErr
	}, progressChan)
	if err != nil {
		return err
	}

	if len(renamedImages) > 0 {
		logger.Info("Renaming images", "count", len(renamedImages), "pattern", baseName)
	}

	if len(moves) == 0 {
		return nil
	}

	if err := os.MkdirAll(liveVideosDir, 0755); err != nil {
		return fmt.Errorf("failed to create %s directory: %w", liveVideosDirName, err)
	}

	// Two-phase rename to avoid overwrites when live video indices swap or shift
	runID := time.Now().UnixNano()
	tempPaths := make([]string, len(moves))

	for i, m := range moves {
		if exifWriter != nil {
			if _, err := exifWriter.WriteVideoOriginalFileNameIfMissing(m.srcPath, filepath.Base(m.srcPath)); err != nil {
				logger.Warn("Failed to write OriginalFileName to live video", "file", m.srcPath, "error", err)
			}
		}

		tempName := fmt.Sprintf("%s%d_%05d%s", tmpRenamePrefix, runID, i, filepath.Ext(m.srcPath))
		tempPath := filepath.Join(liveVideosDir, tempName)
		if err := os.Rename(m.srcPath, tempPath); err != nil {
			return fmt.Errorf("failed to move live video %s to temp: %w", m.srcPath, err)
		}
		tempPaths[i] = tempPath
	}

	for i, tempPath := range tempPaths {
		if err := os.Rename(tempPath, moves[i].finalPath); err != nil {
			return fmt.Errorf("failed to rename live video temp to %s: %w", moves[i].finalPath, err)
		}
	}

	logger.Info("Organised live videos", "count", len(moves), "pattern", baseName)
	return nil
}
