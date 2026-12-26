package backup

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"smon/internal/config"
)

func TestRunByNameReturnsBackupFailure(t *testing.T) {
	cfg := &config.Config{BackupJobs: []config.BackupJob{{Name: "fails", Cron: "0 3 * * *", Enabled: true, TimeoutSec: 5, Steps: []config.BackupStep{{Type: "command", Cmd: []string{"sh", "-c", "exit 7"}}}, Destination: config.Destination{Dir: t.TempDir(), Compress: "gzip"}}}}
	s, err := NewScheduler(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RunByName(context.Background(), "fails"); err == nil {
		t.Fatal("expected backup failure to reach CLI")
	}
}

func TestCommandStepWritesCompressedAtomicArtifact(t *testing.T) {
	dir := t.TempDir()
	job := config.BackupJob{Destination: config.Destination{Dir: dir, Compress: "gzip"}}
	step, err := NewStep(config.BackupStep{Type: "command", Cmd: []string{"sh", "-c", "printf payload"}})
	if err != nil {
		t.Fatal(err)
	}
	path, size, err := step.Run(context.Background(), job, filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if size == 0 {
		t.Fatal("empty artifact")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "payload" {
		t.Fatalf("contents %q", data)
	}
}

func TestCommandStepRemovesPartialOnFailure(t *testing.T) {
	dir := t.TempDir()
	job := config.BackupJob{Destination: config.Destination{Dir: dir, Compress: "zstd"}}
	step := &commandStep{config.BackupStep{Cmd: []string{"sh", "-c", "printf partial; exit 3"}}}
	_, _, err := step.Run(context.Background(), job, filepath.Join(dir, "out"))
	if err == nil {
		t.Fatal("expected command failure")
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("partial artifacts remain: %v", matches)
	}
}

func TestVolumeStepRejectsEmptyName(t *testing.T) {
	_, _, err := (&volumeStep{}).Run(context.Background(), config.BackupJob{}, filepath.Join(t.TempDir(), "out"))
	if err == nil {
		t.Fatal("expected missing volume error")
	}
}
