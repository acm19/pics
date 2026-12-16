package pics

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPairLiveVideosFromIdentities_ContentIdentifierPriority(t *testing.T) {
	heic1 := "/dir/2025_12_December_15_00001.heic"
	heic2 := "/dir/2025_12_December_15_00002.heic"
	mov1 := "/dir/live_videos/2025_12_December_15_00001.mov"
	mov2 := "/dir/live_videos/2025_12_December_15_00002.mov"

	// Both pairs share the same OriginalFileName (two cameras with IMG_0001),
	// and stems are swapped; ContentIdentifier UUIDs must match each pair unambiguously.
	identities := map[string]mediaIdentity{
		heic1: {contentID: "UUID-AAA", originalFileName: "IMG_0001.HEIC", originalStem: "IMG_0001", currentStem: "2025_12_December_15_00001"},
		heic2: {contentID: "UUID-BBB", originalFileName: "IMG_0001.HEIC", originalStem: "IMG_0001", currentStem: "2025_12_December_15_00002"},
		mov1:  {contentID: "UUID-BBB", originalFileName: "IMG_0001.MOV", originalStem: "IMG_0001", currentStem: "2025_12_December_15_00001"},
		mov2:  {contentID: "UUID-AAA", originalFileName: "IMG_0001.MOV", originalStem: "IMG_0001", currentStem: "2025_12_December_15_00002"},
	}

	pairs := pairLiveVideosFromIdentities([]string{heic1, heic2}, []string{mov1, mov2}, identities, false)
	if pairs[heic1] != mov2 {
		t.Errorf("Expected %s paired with %s via ContentIdentifier, got %s", heic1, mov2, pairs[heic1])
	}
	if pairs[heic2] != mov1 {
		t.Errorf("Expected %s paired with %s via ContentIdentifier, got %s", heic2, mov1, pairs[heic2])
	}
}

func TestPairLiveVideosFromIdentities_OriginalFileNameCrashRecovery(t *testing.T) {
	// Simulate an interrupted rename: HEIC was already renamed (and another left as .tmp_rename_),
	// while live videos still have old names (and one left as .tmp_rename_).
	heic1 := "/dir/2025_12_December_15_vacation_00002.heic"
	heic2 := "/dir/.tmp_rename_12345_00001.heic"
	mov1 := "/dir/live_videos/2025_12_December_15_00002.mov"
	mov2 := "/dir/live_videos/.tmp_rename_12345_00000.mov"

	identities := map[string]mediaIdentity{
		heic1: {originalFileName: "IMG_0010.HEIC", originalStem: "IMG_0010", currentStem: "2025_12_December_15_vacation_00002"},
		heic2: {originalFileName: "IMG_0020.HEIC", originalStem: "IMG_0020", currentStem: ".tmp_rename_12345_00001", isTemp: true},
		mov1:  {originalFileName: "IMG_0010.MOV", originalStem: "IMG_0010", currentStem: "2025_12_December_15_00002"},
		mov2:  {originalFileName: "IMG_0020.MOV", originalStem: "IMG_0020", currentStem: ".tmp_rename_12345_00000", isTemp: true},
	}

	pairs := pairLiveVideosFromIdentities([]string{heic1, heic2}, []string{mov1, mov2}, identities, false)
	if pairs[heic1] != mov1 {
		t.Errorf("Expected %s paired with %s via OriginalFileName, got %s", heic1, mov1, pairs[heic1])
	}
	if pairs[heic2] != mov2 {
		t.Errorf("Expected %s paired with %s via OriginalFileName, got %s", heic2, mov2, pairs[heic2])
	}
}

func TestPairLiveVideosFromIdentities_RequireSameStemInOrganiseByDate(t *testing.T) {
	// Two different source subdirectories had IMG_0001 (prefixed folder1- and folder2- in tmpTarget)
	// without ContentIdentifier: folder1 HEIC must NOT cross-pair with folder2 MOV.
	heic1 := "/tmp/folder1-IMG_0001.HEIC"
	mov2 := "/tmp/folder2-IMG_0001.MOV"

	identities := map[string]mediaIdentity{
		heic1: {originalFileName: "IMG_0001.HEIC", originalStem: "IMG_0001", currentStem: "folder1-IMG_0001"},
		mov2:  {originalFileName: "IMG_0001.MOV", originalStem: "IMG_0001", currentStem: "folder2-IMG_0001"},
	}

	pairs := pairLiveVideosFromIdentities([]string{heic1}, []string{mov2}, identities, true)
	if len(pairs) != 0 {
		t.Errorf("Expected no cross-folder pairing when requireSameStemWhenNoUUID is true, got %v", pairs)
	}
}

func TestPairLiveVideos_RealExiftoolOriginalFileNameRecovery(t *testing.T) {
	tmpDir := t.TempDir()
	et := createTestExiftool(t)
	writer := NewExifWriter(et)

	// HEIC keeps IMG_0007 stem while MOV was already renamed to a temp filename but carries OriginalFileName=IMG_0007.MOV
	heicPath := createFile(t, tmpDir, "IMG_0007.HEIC")
	movPath := createValidMOV(t, tmpDir, "IMG_0007.MOV")
	if _, err := writer.WriteVideoOriginalFileNameIfMissing(movPath, "IMG_0007.MOV"); err != nil {
		t.Fatalf("Failed to write OriginalFileName on MOV: %v", err)
	}
	crashedMovPath := filepath.Join(tmpDir, ".tmp_rename_999_00000.mov")
	if err := os.Rename(movPath, crashedMovPath); err != nil {
		t.Fatalf("Failed to rename MOV: %v", err)
	}

	pairs := pairLiveVideos([]string{heicPath}, []string{crashedMovPath}, et, false)
	if pairs[heicPath] != crashedMovPath {
		t.Errorf("Expected %s to pair with %s via MOV OriginalFileName metadata, got %v", heicPath, crashedMovPath, pairs)
	}
}
