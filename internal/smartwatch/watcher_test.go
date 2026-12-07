package smartwatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"nuther/internal/promtext"
	"nuther/internal/smart"
)

func TestWatcherDetectsStartupAndNewDeviceSnapshots(t *testing.T) {
	store := NewStore(t.TempDir())
	hub := NewEventHub("")
	now := time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
	scans := [][]string{
		{"SN-A"},
		{"SN-A", "SN-B"},
	}
	scanIndex := 0
	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   hub,
		Scanner: func() ([]smart.DriveInfo, error) {
			return nil, nil
		},
		Now: func() time.Time {
			now = now.Add(time.Second)
			return now
		},
	})
	watcher.scanner = func() ([]smart.DriveInfo, error) {
		serials := scans[scanIndex]
		if scanIndex < len(scans)-1 {
			scanIndex++
		}
		drives := make([]smart.DriveInfo, 0, len(serials))
		for i, serial := range serials {
			drives = append(drives, testDrive("/dev/sd"+string(rune('a'+i)), serial))
		}
		return drives, nil
	}

	seen := map[string]bool{}
	archived := map[string]bool{}
	if _, err := watcher.detectNewDevices(t.Context(), seen, archived, true); err != nil {
		t.Fatalf("startup detectNewDevices() error = %v", err)
	}
	if _, err := watcher.detectNewDevices(t.Context(), seen, archived, false); err != nil {
		t.Fatalf("new-device detectNewDevices() error = %v", err)
	}

	index, err := store.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex() error = %v", err)
	}
	if len(index.Snapshots) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(index.Snapshots))
	}
	if index.Snapshots[0].Reason != ReasonStartup {
		t.Fatalf("first reason = %q, want %q", index.Snapshots[0].Reason, ReasonStartup)
	}
	if index.Snapshots[1].Reason != ReasonNewDevice {
		t.Fatalf("second reason = %q, want %q", index.Snapshots[1].Reason, ReasonNewDevice)
	}
}

func TestWatcherSnapshotOnceUsesManualReason(t *testing.T) {
	store := NewStore(t.TempDir())
	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now: func() time.Time {
			return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
		},
	})

	records, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err != nil {
		t.Fatalf("SnapshotOnce() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if records[0].Reason != ReasonManual {
		t.Fatalf("reason = %q, want %q", records[0].Reason, ReasonManual)
	}
}

func TestWatcherRunContinuesAfterStartupScanError(t *testing.T) {
	store := NewStore(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	scanCalls := 0
	watcher := NewWatcher(WatcherConfig{
		Store:            store,
		Hub:              NewEventHub(""),
		PollInterval:     time.Millisecond,
		SnapshotInterval: 0,
		Scanner: func() ([]smart.DriveInfo, error) {
			scanCalls++
			if scanCalls == 1 {
				return nil, errors.New("no non-demo drives detected")
			}
			cancel()
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now: func() time.Time {
			return time.Date(2026, 6, 28, 10, 0, scanCalls, 0, time.UTC)
		},
	})

	err := watcher.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
	if scanCalls < 2 {
		t.Fatalf("scan calls = %d, want at least 2", scanCalls)
	}

	index, err := store.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex() error = %v", err)
	}
	if len(index.Snapshots) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(index.Snapshots))
	}
	if index.Snapshots[0].Reason != ReasonNewDevice {
		t.Fatalf("reason = %q, want %q", index.Snapshots[0].Reason, ReasonNewDevice)
	}
}

func TestWatcherStartupSkipsAlreadyArchivedDevice(t *testing.T) {
	store := NewStore(t.TempDir())
	drive := testDrive("/dev/sda", "SN-A")
	if _, err := store.SaveSnapshot(time.Date(2026, 6, 28, 9, 0, 0, 0, time.UTC), ReasonStartup, drive); err != nil {
		t.Fatalf("SaveSnapshot() error = %v", err)
	}

	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{drive}, nil
		},
		Now: func() time.Time {
			return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC)
		},
	})
	index, err := store.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex() error = %v", err)
	}
	archived := map[string]bool{}
	for key := range index.Devices {
		archived[key] = true
	}

	if _, err := watcher.detectNewDevices(t.Context(), map[string]bool{}, archived, true); err != nil {
		t.Fatalf("detectNewDevices() error = %v", err)
	}
	index, err = store.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex() after detect error = %v", err)
	}
	if len(index.Snapshots) != 1 {
		t.Fatalf("snapshots = %d, want existing snapshot only", len(index.Snapshots))
	}
}

func failedDrive(device string) smart.DriveInfo {
	return smart.DriveInfo{Device: device, ScanError: errors.New("smartctl failed")}
}

func readTextfile(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, promtext.FileName))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	return string(data)
}

func TestWatcherSnapshotOncePublishesTextfile(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(t.TempDir())
	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	records, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err != nil {
		t.Fatalf("SnapshotOnce() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	out := readTextfile(t, dir)
	for _, want := range []string{
		`nuther_smart_scan_success{device="/dev/sda"`,
		`nuther_smart_snapshot_timestamp_seconds{device="/dev/sda"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("textfile missing %q:\n%s", want, out)
		}
	}
}

func TestWatcherSnapshotOnceReportsArchivedDriveMissing(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(t.TempDir())
	scan := []smart.DriveInfo{testDrive("/dev/sda", "SN-A"), testDrive("/dev/sdb", "SN-B"), testDrive("/dev/sdc", "SN-C")}
	watcher := NewWatcher(WatcherConfig{
		Store:       store,
		Hub:         NewEventHub(""),
		Scanner:     func() ([]smart.DriveInfo, error) { return scan, nil },
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})
	if _, err := watcher.SnapshotOnce(t.Context(), ReasonManual); err != nil {
		t.Fatalf("first SnapshotOnce() error = %v", err)
	}

	// SN-B is still there but unreadable; SN-C is gone.
	scan = []smart.DriveInfo{testDrive("/dev/sda", "SN-A"), failedDrive("/dev/sdb")}
	if _, err := watcher.SnapshotOnce(t.Context(), ReasonManual); err != nil {
		t.Fatalf("second SnapshotOnce() error = %v", err)
	}

	out := readTextfile(t, dir)
	for _, want := range []string{
		`nuther_smart_drive_present{device="/dev/sda",serial="SN-A",model="Test Drive",type="Unknown",interface="SATA SSD"} 1`,
		`nuther_smart_drive_present{device="/dev/sdb",serial="",model="",type="Unknown",interface=""} 1`,
		`nuther_smart_drive_present{device="/dev/sdc",serial="SN-C",model="Test Drive",type="Unknown",interface="SATA SSD"} 0`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("textfile missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, "nuther_smart_drive_present{"); got != 3 {
		t.Fatalf("textfile has %d drive_present samples, want 3 (the unreadable drive is not also missing):\n%s", got, out)
	}
}

func TestWatcherSnapshotOnceExportFailureStillSavesSnapshot(t *testing.T) {
	store := NewStore(t.TempDir())
	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: filepath.Join(t.TempDir(), "does-not-exist"),
	})

	records, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err == nil {
		t.Fatal("SnapshotOnce() error = nil, want export failure")
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	index, err := store.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex() error = %v", err)
	}
	if len(index.Snapshots) != 1 {
		t.Fatalf("snapshots = %d, want 1 (export failure must not suppress the save)", len(index.Snapshots))
	}
}

func TestWatcherSnapshotOnceMixedRecords(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(t.TempDir())
	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A"), failedDrive("/dev/sdb")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	records, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err != nil {
		t.Fatalf("SnapshotOnce() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1 (only readable drives archived)", len(records))
	}
	out := readTextfile(t, dir)
	if !strings.Contains(out, `nuther_smart_scan_success{device="/dev/sda"`) {
		t.Fatalf("textfile missing successful scan_success:\n%s", out)
	}
	if !strings.Contains(out, `nuther_smart_scan_success{device="/dev/sdb"`) || !strings.Contains(out, `device="/dev/sdb"`) {
		t.Fatalf("textfile missing failed scan_success:\n%s", out)
	}
	if got := strings.Count(out, `device="/dev/sdb"`); got != 2 {
		t.Fatalf("failed drive emitted %d series, want only scan_success and drive_present:\n%s", got, out)
	}
}

func TestWatcherSnapshotOnceAllFailedLeavesFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, promtext.FileName)
	if err := os.WriteFile(path, []byte("previous\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	store := NewStore(t.TempDir())
	watcher := NewWatcher(WatcherConfig{
		Store: store,
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{failedDrive("/dev/sdb")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	records, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err == nil {
		t.Fatal("SnapshotOnce() error = nil, want skipped-publication error")
	}
	if len(records) != 0 {
		t.Fatalf("records = %d, want 0", len(records))
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() after error = %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("file mtime changed: %v -> %v", before.ModTime(), after.ModTime())
	}
	if data, _ := os.ReadFile(path); string(data) != "previous\n" {
		t.Fatalf("file content = %q, want unchanged", data)
	}
}

func TestWatcherNoDrivesLeavesFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, promtext.FileName)
	if err := os.WriteFile(path, []byte("previous\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	watcher := NewWatcher(WatcherConfig{
		Store: NewStore(t.TempDir()),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return nil, errors.New("no non-demo drives detected")
		},
		TextfileDir: dir,
	})
	if _, err := watcher.SnapshotOnce(t.Context(), ReasonManual); err == nil {
		t.Fatal("SnapshotOnce() error = nil, want scan failure")
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() after error = %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("file mtime changed: %v -> %v", before.ModTime(), after.ModTime())
	}
}

// An entirely unreadable fleet must fail SnapshotOnce even when no textfile is
// configured: success requires at least one readable drive.
func TestWatcherSnapshotOnceAllUnreadableWithoutTextfileFails(t *testing.T) {
	watcher := NewWatcher(WatcherConfig{
		Store: NewStore(t.TempDir()),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{failedDrive("/dev/sdb")}, nil
		},
	})

	records, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err == nil {
		t.Fatal("SnapshotOnce() error = nil, want failure when no drive is readable")
	}
	if len(records) != 0 {
		t.Fatalf("records = %d, want 0", len(records))
	}
}

// Archiving and publication are independent: a snapshot-store failure must not
// stop the textfile from being published, and the error must still be returned.
func TestWatcherSnapshotOnceArchiveFailureStillPublishes(t *testing.T) {
	dir := t.TempDir()
	storeFile := filepath.Join(t.TempDir(), "store-is-a-file")
	if err := os.WriteFile(storeFile, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	watcher := NewWatcher(WatcherConfig{
		Store: NewStore(storeFile),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	_, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err == nil {
		t.Fatal("SnapshotOnce() error = nil, want archive failure")
	}
	out := readTextfile(t, dir)
	if !strings.Contains(out, `nuther_smart_scan_success{device="/dev/sda"`) {
		t.Fatalf("textfile not published despite archive failure:\n%s", out)
	}
}

func TestWatcherTextfileDisabled(t *testing.T) {
	dir := t.TempDir()
	// With no TextfileDir the watcher must not write anything, not even into
	// the process working directory where an empty dir would resolve.
	t.Chdir(dir)
	watcher := NewWatcher(WatcherConfig{
		Store: NewStore(t.TempDir()),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
	})
	if _, err := watcher.SnapshotOnce(t.Context(), ReasonManual); err != nil {
		t.Fatalf("SnapshotOnce() error = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("textfile written with output disabled: %v", entries)
	}
}

func TestWatcherRunRefreshesTextfileOnPoll(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var mu sync.Mutex
	scans := 0
	watcher := NewWatcher(WatcherConfig{
		Store:        store,
		Hub:          NewEventHub(""),
		PollInterval: 20 * time.Millisecond,
		Scanner: func() ([]smart.DriveInfo, error) {
			mu.Lock()
			defer mu.Unlock()
			scans++
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return time.Unix(1700000000+int64(scans), 0).UTC()
		},
		TextfileDir: dir,
	})

	done := make(chan error, 1)
	go func() { done <- watcher.Run(ctx) }()

	// The startup publish stamps 1700000001 (the first scan). A poll must
	// replace the file with a strictly later stamp; any later poll may
	// legitimately overwrite it again, so the value is not pinned.
	const startupStamp = int64(1700000001)
	deadline := time.Now().Add(3 * time.Second)
	refreshed := false
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(dir, promtext.FileName))
		if err == nil {
			if stamp, ok := textfileStamp(string(data)); ok && stamp > startupStamp {
				refreshed = true
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	if !refreshed {
		t.Fatal("textfile was not refreshed with a later stamp on a poll tick")
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
}

// textfileStamp returns the snapshot timestamp of a rendered textfile,
// identified by its metric name so an arbitrary line cannot satisfy it.
func textfileStamp(data string) (int64, bool) {
	const metric = "nuther_smart_snapshot_timestamp_seconds{"
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, metric) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		stamp, err := strconv.ParseInt(fields[len(fields)-1], 10, 64)
		if err != nil {
			return 0, false
		}
		return stamp, true
	}
	return 0, false
}

func TestWatcherRunTextfileNeverPublishedFails(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	scanCalls := 0
	watcher := NewWatcher(WatcherConfig{
		Store:        NewStore(t.TempDir()),
		Hub:          NewEventHub(""),
		PollInterval: time.Millisecond,
		Scanner: func() ([]smart.DriveInfo, error) {
			scanCalls++
			if scanCalls >= 2 {
				cancel()
			}
			return nil, errors.New("no non-demo drives detected")
		},
		TextfileDir: t.TempDir(),
	})

	err := watcher.Run(ctx)
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want non-zero publication failure", err)
	}
}

func TestWatcherRunWithoutTextfileCancelsCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	scanCalls := 0
	watcher := NewWatcher(WatcherConfig{
		Store:        NewStore(t.TempDir()),
		Hub:          NewEventHub(""),
		PollInterval: time.Millisecond,
		Scanner: func() ([]smart.DriveInfo, error) {
			scanCalls++
			if scanCalls >= 2 {
				cancel()
			}
			return nil, errors.New("no non-demo drives detected")
		},
	})

	err := watcher.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
}

// blockedSnapshotStore returns a store whose "snapshots" path is a regular
// file, so every SaveSnapshot fails while LoadIndex keeps working.
func blockedSnapshotStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "snapshots"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return NewStore(dir)
}

func waitForTextfile(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(dir, promtext.FileName))
		if err == nil && strings.Contains(string(data), `nuther_smart_scan_success{device="/dev/sda"`) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("textfile was never published")
}

// An interval snapshot can publish the textfile and still return an archive
// error through errors.Join. The final "never published" verdict must follow
// publication, not the aggregate error.
func TestWatcherRunPublishedDespiteArchiveError(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	scans := 0
	watcher := NewWatcher(WatcherConfig{
		Store:            blockedSnapshotStore(t),
		Hub:              NewEventHub(""),
		PollInterval:     time.Hour,
		SnapshotInterval: 5 * time.Millisecond,
		Scanner: func() ([]smart.DriveInfo, error) {
			scans++
			if scans == 1 {
				return nil, errors.New("startup discovery failed")
			}
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	done := make(chan error, 1)
	go func() { done <- watcher.Run(ctx) }()

	waitForTextfile(t, dir)
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled (the textfile was published)", err)
	}
}

// The startup archive failure must not suppress the startup export.
func TestWatcherRunStartupArchiveFailureStillPublishes(t *testing.T) {
	dir := t.TempDir()
	watcher := NewWatcher(WatcherConfig{
		Store: blockedSnapshotStore(t),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	if err := watcher.Run(t.Context()); err == nil {
		t.Fatal("Run() error = nil, want the archive failure")
	}
	readTextfile(t, dir)
}

// The polling archive failure must not suppress the periodic export.
func TestWatcherRunPollArchiveFailureStillPublishes(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	scans := 0
	watcher := NewWatcher(WatcherConfig{
		Store:        blockedSnapshotStore(t),
		Hub:          NewEventHub(""),
		PollInterval: 5 * time.Millisecond,
		Scanner: func() ([]smart.DriveInfo, error) {
			scans++
			if scans == 1 {
				return nil, errors.New("startup discovery failed")
			}
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	done := make(chan error, 1)
	go func() { done <- watcher.Run(ctx) }()

	waitForTextfile(t, dir)
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled (the textfile was published)", err)
	}
}

// An aggregate of two independent failures must expose both causes, not just
// the first one: the archive/store cause and the export cause must both be
// present, so a duplicated export error cannot pass as a joined pair.
func TestWatcherSnapshotOnceJoinsArchiveAndExportErrors(t *testing.T) {
	// The textfile dir does not exist, so the export fails on every OS.
	textfileDir := filepath.Join(t.TempDir(), "does-not-exist")
	// Block archiving with a regular file where the store expects a
	// "snapshots" directory. This fails on every OS too (POSIX reports
	// ENOTDIR, Windows reports ERROR_PATH_NOT_FOUND), and capturing the store
	// dir lets each joined cause be attributed to its own failure by path.
	storeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(storeDir, "snapshots"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	watcher := NewWatcher(WatcherConfig{
		Store: NewStore(storeDir),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: textfileDir,
	})

	_, err := watcher.SnapshotOnce(t.Context(), ReasonManual)
	if err == nil {
		t.Fatal("SnapshotOnce() error = nil, want both failures")
	}
	var joined interface{ Unwrap() []error }
	if !errors.As(err, &joined) {
		t.Fatalf("SnapshotOnce() error = %v, want joined causes", err)
	}
	causes := joined.Unwrap()
	if len(causes) < 2 {
		t.Fatalf("SnapshotOnce() error = %v, want both causes joined", err)
	}
	// Attribute causes by the path each failure names, not by error kind:
	// Windows aliases ENOTDIR to ERROR_PATH_NOT_FOUND, which os.ErrNotExist
	// also matches, so errors.Is cannot tell the archive cause from the export
	// cause there. Requiring one cause per path proves both distinct failures
	// are surfaced rather than one duplicated.
	var sawArchive, sawExport bool
	for _, cause := range causes {
		switch {
		case strings.Contains(cause.Error(), storeDir):
			sawArchive = true
		case strings.Contains(cause.Error(), textfileDir):
			sawExport = true
		}
	}
	if !sawArchive || !sawExport {
		t.Fatalf("SnapshotOnce() error = %v, want distinct archive and export causes (archive=%v export=%v)", err, sawArchive, sawExport)
	}
}

// A corrupt index must not gate the scan or the export: the archive error is
// retained, but smartctl is still invoked and the textfile is still written.
func TestWatcherRunCorruptIndexStillScansAndPublishes(t *testing.T) {
	dir := t.TempDir()
	storeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(storeDir, "index.json"), []byte("{"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	scans := 0
	watcher := NewWatcher(WatcherConfig{
		Store: NewStore(storeDir),
		Hub:   NewEventHub(""),
		Scanner: func() ([]smart.DriveInfo, error) {
			scans++
			return []smart.DriveInfo{testDrive("/dev/sda", "SN-A")}, nil
		},
		Now:         func() time.Time { return time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) },
		TextfileDir: dir,
	})

	err := watcher.Run(t.Context())
	if err == nil {
		t.Fatal("Run() error = nil, want the index error retained")
	}
	if !strings.Contains(err.Error(), "unexpected end of JSON input") {
		t.Fatalf("Run() error = %v, want the corrupt-index cause retained", err)
	}
	if got := strings.Count(err.Error(), "unexpected end of JSON input"); got != 1 {
		t.Fatalf("Run() error mentions the parse error %d times, want once: %v", got, err)
	}
	if scans == 0 {
		t.Fatal("Run() never invoked the scanner")
	}
	out := readTextfile(t, dir)
	if !strings.Contains(out, `nuther_smart_scan_success{device="/dev/sda"`) {
		t.Fatalf("textfile not published despite the corrupt index:\n%s", out)
	}
}
