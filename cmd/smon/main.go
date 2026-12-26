package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/coreos/go-systemd/v22/daemon"
	"smon/internal/backup"
	"smon/internal/config"
	"smon/internal/monitor"
	"smon/internal/notifier"
)

var buildMode = "release"

func init() { backup.SetVerbose(buildMode == "development") }

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	switch os.Args[1] {
	case "run":
		cmdRun(os.Args[2:])
	case "backup":
		cmdBackup(os.Args[2:])
	case "notify":
		cmdNotify(os.Args[2:])
	default:
		usage()
		os.Exit(1)
	}
}

// cmdRun 常驻模式：加载配置 → 启动 monitor + scheduler → sd_notify READY → 等信号。
// TODO(codex): 实现。SIGHUP 重载配置，SIGTERM/SIGINT 优雅退出。
func cmdRun(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	path := fs.String("config", "config.yaml", "config file")
	_ = fs.Parse(args)
	cfg, err := config.Load(*path)
	fatalIf(err)
	n := notifier.New(cfg.Bark)
	m := monitor.New(cfg.Monitor, n)
	scheduler, err := backup.NewScheduler(cfg, n)
	fatalIf(err)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)
	defer signal.Stop(sighup)
	go m.Run(ctx)
	schedCancel := startScheduler(ctx, scheduler)
	defer schedCancel()
	_, _ = daemon.SdNotify(false, daemon.SdNotifyReady)
	for {
		select {
		case <-ctx.Done():
			return
		case <-sighup:
			next, err := config.Load(*path)
			if err != nil {
				fmt.Fprintln(os.Stderr, "config reload failed:", err)
				continue
			}
			nextScheduler, err := backup.NewScheduler(next, n)
			if err != nil {
				fmt.Fprintln(os.Stderr, "config reload failed:", err)
				continue
			}
			schedCancel()
			scheduler = nextScheduler
			m = monitor.New(next.Monitor, n)
			go m.Run(ctx)
			schedCancel = startScheduler(ctx, scheduler)
			fmt.Fprintln(os.Stderr, "configuration reloaded")
		}
	}
}

func startScheduler(parent context.Context, s *backup.Scheduler) context.CancelFunc {
	ctx, cancel := context.WithCancel(parent)
	go s.Start(ctx)
	return cancel
}

// cmdBackup 子命令：run <name> / list。
// TODO(codex): 实现。run 加载配置 → scheduler.RunByName；list 打印 job 名和 cron。
func cmdBackup(args []string) {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	path := fs.String("config", "config.yaml", "config file")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 {
		fatalIf(fmt.Errorf("usage: smon backup <list|run name>"))
	}
	cfg, err := config.Load(*path)
	fatalIf(err)
	n := notifier.New(cfg.Bark)
	s, err := backup.NewScheduler(cfg, n)
	fatalIf(err)
	switch rest[0] {
	case "list":
		for _, j := range cfg.BackupJobs {
			fmt.Printf("%s\t%s\t%t\n", j.Name, j.Cron, j.Enabled)
		}
	case "run":
		if len(rest) < 2 {
			fatalIf(fmt.Errorf("backup run requires a job name"))
		}
		fatalIf(s.RunByName(context.Background(), rest[1]))
	default:
		fatalIf(fmt.Errorf("unknown backup command %q", rest[0]))
	}
}

// cmdNotify 子命令：test。
// TODO(codex): 实现。加载配置 → notifier.SendTest。
func cmdNotify(args []string) {
	fs := flag.NewFlagSet("notify", flag.ExitOnError)
	path := fs.String("config", "config.yaml", "config file")
	_ = fs.Parse(args)
	if len(fs.Args()) != 1 || fs.Args()[0] != "test" {
		fatalIf(fmt.Errorf("usage: smon notify test"))
	}
	cfg, err := config.Load(*path)
	fatalIf(err)
	fatalIf(notifier.New(cfg.Bark).SendTest(context.Background()))
}

func usage() { fmt.Println("usage: smon <run|backup|notify> ...") }

func fatalIf(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
