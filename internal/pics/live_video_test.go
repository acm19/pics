package pics

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestReadMediaIdentities_NilExiftoolAndContentIdentifier(t *testing.T) {
	// Nil exiftool still populates currentStem and isTemp cleanly
	ids := readMediaIdentities([]string{"/dir/IMG_0001.HEIC", "/dir/.tmp_rename_1_00000.mov"}, nil)
	if ids["/dir/IMG_0001.HEIC"].currentStem != "IMG_0001" || ids["/dir/IMG_0001.HEIC"].isTemp {
		t.Errorf("Unexpected identity for HEIC: %+v", ids["/dir/IMG_0001.HEIC"])
	}
	if !ids["/dir/.tmp_rename_1_00000.mov"].isTemp {
		t.Errorf("Expected temp file identity to have isTemp=true")
	}

	// Real exiftool extraction of ContentIdentifier from QuickTime MOV
	tmpDir := t.TempDir()
	movPath := createValidMOV(t, tmpDir, "IMG_0099.MOV")
	cmd := exec.Command("exiftool", "-m", "-Keys:ContentIdentifier=UUID-LIVE-1234", "-overwrite_original", movPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to write ContentIdentifier for test: %v (%s)", err, string(out))
	}

	et := createTestExiftool(t)
	realIDs := readMediaIdentities([]string{movPath}, et)
	if realIDs[movPath].contentID != "UUID-LIVE-1234" {
		t.Errorf("Expected ContentIdentifier 'UUID-LIVE-1234', got %q", realIDs[movPath].contentID)
	}
}

func TestPairLiveVideosFromIdentities_EdgeCases(t *testing.T) {
	// Empty inputs
	if pairs := pairLiveVideosFromIdentities(nil, []string{"/a.mov"}, nil, false); len(pairs) != 0 {
		t.Errorf("Expected empty pairs for empty HEIC list, got %v", pairs)
	}
	if pairs := pairLiveVideos(nil, nil, nil, false); len(pairs) != 0 {
		t.Errorf("Expected empty pairs for empty inputs, got %v", pairs)
	}

	// Tier 3 case-insensitive stem match (requireSameStemWhenNoUUID=true) and temp-file skip without metadata
	h1 := "/tmp/folder-img_0001.heic"
	hTemp := "/tmp/.tmp_rename_1_00000.heic"
	m1 := "/tmp/folder-IMG_0001.MOV"
	mTemp := "/tmp/.tmp_rename_1_00000.mov"
	identities := map[string]mediaIdentity{
		h1:    {currentStem: "folder-img_0001"},
		hTemp: {currentStem: ".tmp_rename_1_00000", isTemp: true},
		m1:    {currentStem: "folder-IMG_0001"},
		mTemp: {currentStem: ".tmp_rename_1_00000", isTemp: true},
	}
	pairs := pairLiveVideosFromIdentities([]string{h1, hTemp}, []string{m1, mTemp}, identities, true)
	if pairs[h1] != m1 || len(pairs) != 1 {
		t.Errorf("Expected only case-insensitive pair %s -> %s, got %v", h1, m1, pairs)
	}

	// Same temp files with requireSameStemWhenNoUUID=false must also skip empty lookupStem cleanly
	pairs2 := pairLiveVideosFromIdentities([]string{hTemp}, []string{mTemp}, identities, false)
	if len(pairs2) != 0 {
		t.Errorf("Expected no pairs for metadata-less temp files, got %v", pairs2)
	}

	// Multiple HEICs sharing same OriginalFileName exercises usedHEIC skipping in selectBestHEICCandidate
	ha := "/dir/a.heic"
	hb := "/dir/b.heic"
	ma := "/dir/a.mov"
	mb := "/dir/c.mov"
	dupIDs := map[string]mediaIdentity{
		ha: {originalStem: "IMG_0001", currentStem: "a"},
		hb: {originalStem: "IMG_0001", currentStem: "b"},
		ma: {originalStem: "IMG_0001", currentStem: "a"},
		mb: {originalStem: "IMG_0001", currentStem: "c"},
	}
	dupPairs := pairLiveVideosFromIdentities([]string{ha, hb}, []string{ma, mb}, dupIDs, false)
	if dupPairs[ha] != ma || dupPairs[hb] != mb {
		t.Errorf("Expected %s->%s and %s->%s, got %v", ha, ma, hb, mb, dupPairs)
	}
}

func TestDiscoverAndRenameLiveVideos_InvalidAndErrorPaths(t *testing.T) {
	et := createTestExiftool(t)
	ext := NewExtensions()

	// Nonexistent directory
	if _, err := discoverDirectoryLiveVideos("/nonexistent/dir/path", et, ext); err == nil {
		t.Error("Expected error for nonexistent directory")
	}
	if err := renameImagesAndLiveVideos("/nonexistent/dir/path", "base", NewFileRenamer(et), NewExifWriter(et), et, ext, nil, nil); err == nil {
		t.Error("Expected error from renameImagesAndLiveVideos for nonexistent directory")
	}

	// Directory with 0-byte files in root and live_videos/ plus a subdirectory inside live_videos/
	tmpDir := t.TempDir()
	liveDir := filepath.Join(tmpDir, liveVideosDirName)
	if err := os.MkdirAll(filepath.Join(liveDir, "nested_dir"), 0755); err != nil {
		t.Fatalf("Failed to create nested_dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "empty.heic"), []byte{}, 0644); err != nil {
		t.Fatalf("Failed to create empty.heic: %v", err)
	}
	if err := os.WriteFile(filepath.Join(liveDir, "empty.mov"), []byte{}, 0644); err != nil {
		t.Fatalf("Failed to create empty.mov: %v", err)
	}
	createFile(t, tmpDir, "valid.heic")
	createFile(t, liveDir, "valid.mov")

	pairing, err := discoverDirectoryLiveVideos(tmpDir, et, ext)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if len(pairing.heicToLiveMov) != 1 {
		t.Errorf("Expected 1 valid pair, got %d", len(pairing.heicToLiveMov))
	}

	// MkdirAll failure when live_videos path is blocked by an existing regular file
	blockedDir := t.TempDir()
	createFile(t, blockedDir, "pic.heic")
	createFile(t, blockedDir, "pic.mov")
	createFile(t, blockedDir, liveVideosDirName) // Regular file blocks creating live_videos directory
	if err := renameImagesAndLiveVideos(blockedDir, "2023_06_June_15", NewFileRenamer(et), NewExifWriter(et), et, ext, nil, nil); err == nil {
		t.Error("Expected error when live_videos path is an existing regular file")
	}

	// Non-IsNotExist stat error on live_videos (symlink loop -> ELOOP) must return an error
	loopDir := t.TempDir()
	loopPath := filepath.Join(loopDir, liveVideosDirName)
	if err := os.Symlink(loopPath, loopPath); err != nil {
		t.Fatalf("Failed to create symlink loop: %v", err)
	}
	if _, err := discoverDirectoryLiveVideos(loopDir, et, ext); err == nil {
		t.Error("Expected error when stat on live_videos fails with ELOOP")
	}
}

func TestRenameImagesAndLiveVideos_CaseInsensitiveOrphanCollisionPreventsImageMutation(t *testing.T) {
	tmpDir := t.TempDir()
	liveDir := filepath.Join(tmpDir, liveVideosDirName)
	if err := os.MkdirAll(liveDir, 0755); err != nil {
		t.Fatalf("Failed to create live_videos dir: %v", err)
	}

	// Uppercase .MOV orphan must collide with lowercased target .mov
	createFile(t, liveDir, "2023_06_June_15_00001.MOV")
	createFile(t, tmpDir, "2023_06_June_15_00002.heic")
	createFile(t, liveDir, "2023_06_June_15_00002.mov")

	et := createTestExiftool(t)
	ext := NewExtensions()
	err := renameImagesAndLiveVideos(tmpDir, "2023_06_June_15", NewFileRenamer(et), NewExifWriter(et), et, ext, nil, nil)
	if err == nil {
		t.Fatal("Expected collision error against uppercase .MOV orphan")
	}

	// Verify zero image mutations occurred on disk so retry cannot mis-pair with the orphan
	assertFileExists(t, filepath.Join(tmpDir, "2023_06_June_15_00002.heic"))
	assertFileNotExists(t, filepath.Join(tmpDir, "2023_06_June_15_00001.heic"))
	assertFileExists(t, filepath.Join(liveDir, "2023_06_June_15_00001.MOV"))
	assertFileExists(t, filepath.Join(liveDir, "2023_06_June_15_00002.mov"))
}

func TestRenameImagesAndLiveVideos_NonDirOrNonMovCollisionPreventsImageMutation(t *testing.T) {
	t.Run("live_videos path is an existing regular file", func(t *testing.T) {
		tmpDir := t.TempDir()
		createFile(t, tmpDir, "IMG_0001.HEIC")
		createFile(t, tmpDir, "IMG_0001.MOV")
		createFile(t, tmpDir, liveVideosDirName) // regular file blocking live_videos/

		et := createTestExiftool(t)
		ext := NewExtensions()
		err := renameImagesAndLiveVideos(tmpDir, "2023_06_June_15", NewFileRenamer(et), NewExifWriter(et), et, ext, nil, nil)
		if err == nil {
			t.Fatal("Expected error when live_videos exists as a regular file")
		}
		assertFileExists(t, filepath.Join(tmpDir, "IMG_0001.HEIC"))
		assertFileNotExists(t, filepath.Join(tmpDir, "2023_06_June_15_00001.heic"))
	})

	t.Run("zero-byte file or subdirectory in live_videos blocks rename", func(t *testing.T) {
		for _, kind := range []string{"zero_byte", "subdir"} {
			t.Run(kind, func(t *testing.T) {
				tmpDir := t.TempDir()
				liveDir := filepath.Join(tmpDir, liveVideosDirName)
				if err := os.MkdirAll(liveDir, 0755); err != nil {
					t.Fatalf("Failed to create live_videos dir: %v", err)
				}
				blocker := filepath.Join(liveDir, "2023_06_June_15_00001.MOV")
				if kind == "zero_byte" {
					if err := os.WriteFile(blocker, []byte{}, 0644); err != nil {
						t.Fatalf("Failed to create 0-byte blocker: %v", err)
					}
				} else {
					if err := os.MkdirAll(blocker, 0755); err != nil {
						t.Fatalf("Failed to create subdir blocker: %v", err)
					}
				}

				createFile(t, tmpDir, "IMG_0001.HEIC")
				createFile(t, tmpDir, "IMG_0001.MOV")

				et := createTestExiftool(t)
				ext := NewExtensions()
				err := renameImagesAndLiveVideos(tmpDir, "2023_06_June_15", NewFileRenamer(et), NewExifWriter(et), et, ext, nil, nil)
				if err == nil {
					t.Fatalf("Expected collision error for %s blocker in live_videos", kind)
				}
				assertFileExists(t, filepath.Join(tmpDir, "IMG_0001.HEIC"))
				assertFileNotExists(t, filepath.Join(tmpDir, "2023_06_June_15_00001.heic"))
			})
		}
	})
}

func TestBuildLiveVideoMoves_LiveVideosDirStatAndReadErrors(t *testing.T) {
	t.Run("Lstat error when live_videos parent is a regular file", func(t *testing.T) {
		tmpDir := t.TempDir()
		notADir := createFile(t, tmpDir, "not_a_dir")
		heicPath := createFile(t, tmpDir, "IMG_0001.HEIC")
		movPath := createFile(t, tmpDir, "IMG_0001.MOV")
		plan := []RenamedFile{{OldPath: heicPath, NewPath: filepath.Join(tmpDir, "2023_06_June_15_00001.heic")}}
		pairing := &liveVideoPairing{heicToLiveMov: map[string]string{heicPath: movPath}}
		if _, err := buildLiveVideoMoves(plan, pairing, filepath.Join(notADir, liveVideosDirName)); err == nil {
			t.Fatal("Expected error when inspecting live_videos path fails with ENOTDIR")
		}
	})

	t.Run("ReadDir error on unreadable live_videos directory", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("Skipping chmod 0000 test on Windows or root")
		}
		tmpDir := t.TempDir()
		liveDir := filepath.Join(tmpDir, liveVideosDirName)
		if err := os.MkdirAll(liveDir, 0755); err != nil {
			t.Fatalf("Failed to create live_videos dir: %v", err)
		}
		if err := os.Chmod(liveDir, 0000); err != nil {
			t.Fatalf("Failed to chmod live_videos dir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(liveDir, 0755) })

		heicPath := createFile(t, tmpDir, "IMG_0001.HEIC")
		movPath := createFile(t, tmpDir, "IMG_0001.MOV")
		plan := []RenamedFile{{OldPath: heicPath, NewPath: filepath.Join(tmpDir, "2023_06_June_15_00001.heic")}}
		pairing := &liveVideoPairing{heicToLiveMov: map[string]string{heicPath: movPath}}
		if _, err := buildLiveVideoMoves(plan, pairing, liveDir); err == nil {
			t.Fatal("Expected error when reading unreadable live_videos directory")
		}
	})
}

func TestDiscoverDirectoryLiveVideos_SkipsHiddenDotFiles(t *testing.T) {
	tmpDir := t.TempDir()
	liveDir := filepath.Join(tmpDir, liveVideosDirName)
	if err := os.MkdirAll(liveDir, 0755); err != nil {
		t.Fatalf("Failed to create live_videos dir: %v", err)
	}

	// AppleDouble hidden files in root and live_videos must be ignored
	createFile(t, tmpDir, "._IMG_0001.HEIC")
	createFile(t, tmpDir, "._IMG_0001.MOV")
	createFile(t, liveDir, "._2023_06_June_15_00001.mov")
	createFile(t, tmpDir, "IMG_0001.HEIC")
	createFile(t, tmpDir, "IMG_0001.MOV")

	et := createTestExiftool(t)
	ext := NewExtensions()
	pairing, err := discoverDirectoryLiveVideos(tmpDir, et, ext)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	if len(pairing.heicToLiveMov) != 1 {
		t.Errorf("Expected exactly 1 pair, got %d: %v", len(pairing.heicToLiveMov), pairing.heicToLiveMov)
	}
	if len(pairing.untouchedOrphans) != 0 {
		t.Errorf("Expected hidden dot file in live_videos not to be tracked as orphan, got %v", pairing.untouchedOrphans)
	}
}

func TestPairLiveVideosFromIdentities_RejectsConflictingContentIDs(t *testing.T) {
	// Tier 2 (OriginalFileName): conflicting non-empty ContentIdentifier UUIDs must NOT pair
	h1 := "/dir/2023_06_June_15_00001.heic"
	m1 := "/dir/live_videos/2023_06_June_15_00001.mov"
	idsTier2 := map[string]mediaIdentity{
		h1: {contentID: "UUID-AAA", originalStem: "IMG_0001", currentStem: "2023_06_June_15_00001"},
		m1: {contentID: "UUID-BBB", originalStem: "IMG_0001", currentStem: "2023_06_June_15_00001"},
	}
	if pairs := pairLiveVideosFromIdentities([]string{h1}, []string{m1}, idsTier2, false); len(pairs) != 0 {
		t.Errorf("Expected no Tier 2 pairing when ContentIdentifier UUIDs conflict, got %v", pairs)
	}

	// Tier 2: skips conflicting candidate on current-stem and original-stem preferences, picking compatible candidate
	hConflict := "/dir/IMG_0001.heic"
	hCompat := "/dir/other_name.heic"
	mTarget := "/dir/IMG_0001.mov"
	idsFallback := map[string]mediaIdentity{
		hConflict: {contentID: "UUID-AAA", originalStem: "IMG_0001", currentStem: "IMG_0001"},
		hCompat:   {contentID: "", originalStem: "img_0001", currentStem: "other_name"},
		mTarget:   {contentID: "UUID-BBB", originalStem: "IMG_0001", currentStem: "IMG_0001"},
	}
	pairsFallback := pairLiveVideosFromIdentities([]string{hConflict, hCompat}, []string{mTarget}, idsFallback, false)
	if pairsFallback[hCompat] != mTarget || len(pairsFallback) != 1 {
		t.Errorf("Expected %s -> %s skipping conflicting %s, got %v", hCompat, mTarget, hConflict, pairsFallback)
	}

	// Tier 3 (exact and case-insensitive stem with requireSameStemWhenNoUUID=true): conflicting UUIDs must NOT pair
	hExact := "/tmp/IMG_0002.HEIC"
	mExact := "/tmp/IMG_0002.MOV"
	hCase := "/tmp/img_0003.heic"
	mCase := "/tmp/IMG_0003.MOV"
	idsTier3 := map[string]mediaIdentity{
		hExact: {contentID: "UUID-111", currentStem: "IMG_0002"},
		mExact: {contentID: "UUID-222", currentStem: "IMG_0002"},
		hCase:  {contentID: "UUID-333", currentStem: "img_0003"},
		mCase:  {contentID: "UUID-444", currentStem: "IMG_0003"},
	}
	if pairs := pairLiveVideosFromIdentities([]string{hExact, hCase}, []string{mExact, mCase}, idsTier3, true); len(pairs) != 0 {
		t.Errorf("Expected no Tier 3 pairing when ContentIdentifier UUIDs conflict, got %v", pairs)
	}
}

func TestPairLiveVideos_CaseInsensitiveContentIdentifierUUID(t *testing.T) {
	h := "/tmp/IMG_1001.HEIC"
	m := "/tmp/IMG_9999.MOV"
	ids := map[string]mediaIdentity{
		h: {contentID: "ABCDEF01-2345-6789-ABCD-EF0123456789", currentStem: "IMG_1001"},
		m: {contentID: "abcdef01-2345-6789-abcd-ef0123456789", currentStem: "IMG_9999"},
	}

	if hasConflictingContentID(ids[h], ids[m]) {
		t.Fatal("Expected UUIDs differing only in hex case not to conflict")
	}

	pairs := pairLiveVideosFromIdentities([]string{h}, []string{m}, ids, true)
	if pairs[h] != m {
		t.Errorf("Expected mixed-case ContentIdentifier UUIDs to pair in Tier 1, got %v", pairs)
	}
}
