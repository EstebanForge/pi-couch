package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/EstebanForge/pi-couch/internal/config"
	"github.com/EstebanForge/pi-couch/internal/doctor"
	"github.com/EstebanForge/pi-couch/internal/driver"
	"github.com/EstebanForge/pi-couch/internal/hc"
	"github.com/EstebanForge/pi-couch/internal/pi"
	"github.com/EstebanForge/pi-couch/internal/push"
	"github.com/EstebanForge/pi-couch/internal/rex"
	"github.com/EstebanForge/pi-couch/internal/server"
	"github.com/EstebanForge/pi-couch/internal/store"
	"github.com/EstebanForge/pi-couch/internal/update"
)

func main() {
	// doctor must run before RecoverBoot: a diagnostic call must never
	// count as a boot or trigger a rollback.
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		os.Exit(doctor.Run(os.Args[2:], os.Stdout, os.Stderr))
	}

	showVersion := flag.Bool("version", false, "print version and exit")
	addr := flag.String("addr", "", "listen address override (config: addr)")
	sessions := flag.String("sessions", "", "pi sessions root override (config: sessions_dir)")
	origin := flag.String("origin", "", "public https origin override (config: origin)")
	flag.Parse()

	if *showVersion {
		fmt.Println(server.Version)
		return
	}

	// Rollback decision before anything else: the previous binary may
	// have failed exactly here, in config load.
	if dir, err := store.Dir(); err == nil {
		if exe, err := os.Executable(); err == nil {
			update.RecoverBoot(dir, exe, update.HealthyBoot, slog.Default(), server.Version)
		}
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	cfg.Addr = cmp.Or(*addr, cfg.Addr)
	cfg.Origin = cmp.Or(*origin, cfg.Origin)
	cfg.SessionsDir = cmp.Or(*sessions, cfg.SessionsDir)

	if cfg.EnforceToken && cfg.AccessToken == "" {
		slog.Error("access token required: set PICOUCH_ACCESS_TOKEN (or access_token in the config), or set enforce_token = false to run without one")
		os.Exit(1)
	}

	root := cfg.SessionsDir
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			slog.Error("no home dir", "err", err)
			os.Exit(1)
		}
		root = filepath.Join(home, ".pi", "agent", "sessions")
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	// SIGTERM is what systemd sends on stop; without it the process just dies.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.AutoUpdate {
		dir, err := store.Dir()
		if err == nil {
			upd := update.New(logger, server.Version, os.Getenv("GITHUB_TOKEN"), dir)
			go upd.Run(ctx)
		}
	}

	idx := pi.NewIndex(root)
	watcher, err := pi.StartWatcher(ctx, root)
	if err != nil {
		logger.Warn("live updates off", "err", err) // heartbeat still refreshes
		watcher = nil
	}

	st, err := store.New()
	if err != nil {
		logger.Error("state dir", "err", err)
		os.Exit(1)
	}

	// P5 web push: VAPID identity on first run, then one events
	// subscription (ADR-0005 as amended by ADR-0011) pushing stable
	// transitions to subscribers.
	vapid, err := st.VAPID()
	if err != nil {
		logger.Error("vapid keys", "err", err)
		os.Exit(1)
	}
	pusher := &push.Sender{
		Public:     vapid.Public,
		Private:    vapid.Private,
		Subscriber: "mailto:pi-couch@localhost",
		TTL:        3600,
		Timeout:    10 * time.Second,
	}

	notify := notifyFunc(logger, idx, st, pusher)
	var drv driver.Driver
	if cfg.Driver == "rex" {
		rdrv := rex.NewDriver(cfg.RexSocket, server.Version)
		rdrv.Logger = logger
		rdrv.SessionsRoot = cfg.SessionsDir
		rdrv.OnStatus = func(path, name, status string) {
			notify(push.Event{Path: path, Name: name, Status: status})
		}
		drv = rdrv
		go drv.Run(ctx)
	} else {
		var hcc *hc.Client
		if cfg.HCSocket != "" {
			hcc = hc.NewAt(cfg.HCSocket)
		} else {
			hcc = hc.New()
		}
		hcd := hc.NewDriver(hcc)
		hcd.SpawnShell = cfg.SpawnShell
		drv = hcd
		go drv.Run(ctx)
		hcw := push.NewHCWatcher(hcc)
		hcw.OnEvent = notify
		hcw.Log = logger
		go hcw.Run(ctx)
	}

	if err := server.Run(ctx, logger, &cfg, idx, drv, watcher, st, pusher); err != nil {
		logger.Error("server exited", "err", err)
		os.Exit(1)
	}
}

// notifyFunc pushes one transition to every subscription and drops the
// endpoints that answered 410 Gone.
func notifyFunc(logger *slog.Logger, idx *pi.Index, st *store.Store, pusher *push.Sender) func(push.Event) {
	return func(e push.Event) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		name := e.Name
		link := "/"
		if meta, ok := idx.ByPath(e.Path); ok {
			if meta.Name != "" {
				name = meta.Name
			} else if meta.FirstUser != "" {
				name = meta.FirstUser
			}
			link = "/sessions/" + url.PathEscape(meta.Key)
		}
		body := map[string]string{
			"done":    "Agent completed task execution.",
			"blocked": "Agent is blocked and requires input.",
			"idle":    "Agent is idle.",
			"error":   "Agent run failed.",
		}[e.Status]
		subs, err := st.Subs()
		if err != nil {
			logger.Error("push subs", "err", err)
			return
		}
		if len(subs) == 0 {
			return
		}
		dead, err := pusher.Send(ctx, subs, push.Message{
			Title: "Pi Couch: " + name,
			Body:  body,
			URL:   link,
		})
		if err != nil {
			logger.Warn("push send", "err", err)
		}
		if len(dead) > 0 {
			deadSet := make(map[string]bool, len(dead))
			for _, d := range dead {
				deadSet[d] = true
			}
			err := st.UpdateSubs(func(subs []store.Sub) []store.Sub {
				remaining := subs[:0]
				for _, s := range subs {
					if !deadSet[s.Endpoint] {
						remaining = append(remaining, s)
					}
				}
				return remaining
			})
			if err != nil {
				logger.Error("push cleanup", "err", err)
			}
		}
	}
}
