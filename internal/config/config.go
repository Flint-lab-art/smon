package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Bark       BarkConfig    `yaml:"bark"`
	Monitor    MonitorConfig `yaml:"monitor"`
	BackupJobs []BackupJob   `yaml:"backup_jobs"`
}

type BarkConfig struct {
	BaseURL    string `yaml:"base_url"`
	DeviceKey  string `yaml:"device_key"` // 支持 ${ENV} 展开
	Group      string `yaml:"group"`
	QuietHours string `yaml:"quiet_hours"` // "00:00-07:00"，空表示不静默
}

type MonitorConfig struct {
	IntervalSeconds int           `yaml:"interval_seconds"`
	CPU             ThresholdRule `yaml:"cpu"`
	Memory          ThresholdRule `yaml:"memory"`
	IO              IORule        `yaml:"io"`
	Containers      ContainerRule `yaml:"containers"`
}

type ThresholdRule struct {
	WarnPercent     float64 `yaml:"warn_percent"`
	CriticalPercent float64 `yaml:"critical_percent"`
	Consecutive     int     `yaml:"consecutive"` // 连续 N 次超阈值才告警
}

type IORule struct {
	AwaitWarnMS float64 `yaml:"await_warn_ms"`
}

type ContainerRule struct {
	HealthCheck          bool `yaml:"health_check"`
	RestartWarnThreshold int  `yaml:"restart_warn_threshold"`
}

type BackupJob struct {
	Name            string         `yaml:"name"`
	Cron            string         `yaml:"cron"`
	Enabled         bool           `yaml:"enabled"`
	Containers      ContainerOrder `yaml:"containers"`
	StopTimeoutSec  int            `yaml:"stop_timeout_seconds"`
	HealthWaitSec   int            `yaml:"health_wait_seconds"`
	Steps           []BackupStep   `yaml:"steps"`
	Destination     Destination    `yaml:"destination"`
	Retention       Retention      `yaml:"retention"`
	TimeoutSec      int            `yaml:"timeout_seconds"`
	NotifyOnFailure bool           `yaml:"notify_on_failure"`
	NotifyOnSuccess bool           `yaml:"notify_on_success"`
}

type ContainerOrder struct {
	Stop  []string `yaml:"stop"`
	Start []string `yaml:"start"`
}

type BackupStep struct {
	Type      string   `yaml:"type"`      // volume | exec_before_stop | command
	Directory string   `yaml:"directory"` // relative output category directory
	Name      string   `yaml:"name"`      // volume 用
	Prefix    string   `yaml:"prefix"`    // 输出文件名前缀
	Container string   `yaml:"container"` // exec_before_stop 用
	Cmd       []string `yaml:"cmd"`       // exec_before_stop / command 用
}

type Destination struct {
	Dir      string `yaml:"dir"`
	Compress string `yaml:"compress"` // zstd | gzip
}

type Retention struct {
	Days     int `yaml:"days"`
	KeepMin  int `yaml:"keep_min"`
	KeepLast int `yaml:"keep_last"`
}

// Load 读取 YAML、展开环境变量、校验。
// TODO(codex): 实现。步骤：os.ReadFile → yaml.Unmarshal → expandEnv(${VAR}) → Validate()
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	expandEnv(&c)
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate 校验 cron 表达式、阈值范围、必填字段。
// TODO(codex): 实现。cron 用 cron.ParseStandard；stop/start 非空；steps 至少一个；阈值 0-100。
func (c *Config) Validate() error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	for _, pair := range []struct {
		name string
		rule ThresholdRule
	}{{"cpu", c.Monitor.CPU}, {"memory", c.Monitor.Memory}} {
		if pair.rule.WarnPercent < 0 || pair.rule.WarnPercent > 100 || pair.rule.CriticalPercent < 0 || pair.rule.CriticalPercent > 100 {
			return fmt.Errorf("monitor %s thresholds must be between 0 and 100", pair.name)
		}
	}
	for i, job := range c.BackupJobs {
		if strings.TrimSpace(job.Name) == "" {
			return fmt.Errorf("backup_jobs[%d]: name is required", i)
		}
		if _, err := cron.ParseStandard(job.Cron); err != nil {
			return fmt.Errorf("backup job %q: invalid cron: %w", job.Name, err)
		}
		if len(job.Containers.Stop) == 0 && len(job.Containers.Start) != 0 {
			return fmt.Errorf("backup job %q: start containers require stop containers", job.Name)
		}
		if len(job.Steps) == 0 {
			return fmt.Errorf("backup job %q: at least one step is required", job.Name)
		}
	}
	return nil
}

// expandEnv 递归展开所有字符串字段中的 ${VAR}。
// TODO(codex): 实现。用反射遍历结构体，或手动逐字段 os.ExpandEnv。手写逐字段更简单，字段不多。
func expandEnv(c *Config) {
	if c == nil {
		return
	}
	c.Bark.BaseURL = os.ExpandEnv(c.Bark.BaseURL)
	c.Bark.DeviceKey = os.ExpandEnv(c.Bark.DeviceKey)
	c.Bark.Group = os.ExpandEnv(c.Bark.Group)
	c.Bark.QuietHours = os.ExpandEnv(c.Bark.QuietHours)
	for i := range c.BackupJobs {
		j := &c.BackupJobs[i]
		j.Name = os.ExpandEnv(j.Name)
		j.Cron = os.ExpandEnv(j.Cron)
		j.Destination.Dir = os.ExpandEnv(j.Destination.Dir)
		for k := range j.Containers.Stop {
			j.Containers.Stop[k] = os.ExpandEnv(j.Containers.Stop[k])
		}
		for k := range j.Containers.Start {
			j.Containers.Start[k] = os.ExpandEnv(j.Containers.Start[k])
		}
		for k := range j.Steps {
			s := &j.Steps[k]
			s.Name = os.ExpandEnv(s.Name)
			s.Directory = os.ExpandEnv(s.Directory)
			s.Prefix = os.ExpandEnv(s.Prefix)
			s.Container = os.ExpandEnv(s.Container)
			for x := range s.Cmd {
				s.Cmd[x] = os.ExpandEnv(s.Cmd[x])
			}
		}
	}
}

// ResolveSecret 支持 device_key 直接写值，或写文件路径（LoadCredential 注入）。
// TODO(codex): 实现。如果值是路径（以 / 开头且文件存在）就读文件内容，否则原样返回。
func ResolveSecret(s string) string {
	if strings.HasPrefix(s, "/") {
		if b, err := os.ReadFile(s); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return s
}

// QuietHoursRange 解析 "00:00-07:00" 为两个 time.Duration（从午夜起）。
// TODO(codex): 实现。空字符串返回 (0, 0, false)。
func QuietHoursRange(s string) (start, end time.Duration, ok bool) {
	if s == "" {
		return 0, 0, false
	}
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	parse := func(v string) (time.Duration, bool) {
		t, err := time.Parse("15:04", v)
		if err != nil {
			return 0, false
		}
		return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, true
	}
	start, ok = parse(parts[0])
	if !ok {
		return 0, 0, false
	}
	end, ok = parse(parts[1])
	if !ok || start == end {
		return 0, 0, false
	}
	return start, end, true
}
