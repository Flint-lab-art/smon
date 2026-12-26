package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := `bark:\n  base_url: https://example.test\nmonitor:\n  cpu:\n    warn_percent: 80\nbackup_jobs:\n  - name: nightly\n    cron: "0 3 * * *"\n    containers:\n      stop: [web]\n    steps:\n      - type: volume\n        name: data\n`
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(data, `\n`, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Bark.BaseURL != "https://example.test" || len(c.BackupJobs) != 1 || c.BackupJobs[0].Name != "nightly" {
		t.Fatalf("unexpected config: %#v", c)
	}
}

func TestLoadExpandsEnvironment(t *testing.T) {
	t.Setenv("SMON_TEST_KEY", "secret-value")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("bark:\n  device_key: ${SMON_TEST_KEY}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Bark.DeviceKey != "secret-value" {
		t.Fatalf("device key = %q", c.Bark.DeviceKey)
	}
}

func TestValidateRejectsInvalidCron(t *testing.T) {
	c := &Config{BackupJobs: []BackupJob{{Name: "broken", Cron: "not a cron", Steps: []BackupStep{{Type: "volume"}}}}}
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid cron error")
	}
}
