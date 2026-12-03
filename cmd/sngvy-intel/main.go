package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/api"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/config"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/dispatcher"
	gh "git.cherryon.art/cherrygit/sngvy-intel/internal/github"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/queue"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/store"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/telegram"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/worker"
	"github.com/hibiken/asynq"
)

func main() {
	if len(os.Args) < 2 {
		fatal("usage: sngvy-intel <api|worker|analysis-worker|dispatcher|scheduler|telegram|sync-all|healthcheck>")
	}
	mode := os.Args[1]
	if mode == "healthcheck" {
		healthcheck()
		return
	}
	cfgPath := os.Getenv("SNGVY_CONFIG")
	if cfgPath == "" {
		cfgPath = "config/config.yaml"
	}
	cfg, e := config.Load(cfgPath)
	if e != nil {
		fatal("config: " + e.Error())
	}
	manifestPath := os.Getenv("SNGVY_REPOSITORY_MANIFEST")
	if manifestPath == "" {
		manifestPath = "config/repositories/manifest.yaml"
	}
	manifestRepos, e := config.LoadRepositoryManifest(manifestPath)
	if e != nil {
		fatal("repository manifest: " + e.Error())
	}
	cfg.GitHub.Repos = manifestRepos
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, e := store.Open(cfg.Database.Path)
	if e != nil {
		fatal("database: " + e.Error())
	}
	defer db.Close()
	redisPassword := config.Env(cfg.Redis.PasswordEnv)
	q, e := queue.New(cfg.Redis.Address, redisPassword, cfg.Redis.DB, cfg.Redis.Namespace)
	if e != nil {
		fatal("queue: " + e.Error())
	}
	defer q.Close()
	for _, r := range cfg.GitHub.Repos {
		_, seedErr := db.DB.ExecContext(ctx, `INSERT INTO repositories(owner,name,branch,profile,upstream) VALUES(?,?,?,?,?) ON CONFLICT(owner,name) DO UPDATE SET branch=excluded.branch,profile=excluded.profile,upstream=excluded.upstream`, r.Owner, r.Name, r.Branch, r.Profile, r.Upstream)
		if seedErr != nil {
			fatal("seed repositories: " + seedErr.Error())
		}
	}
	token := config.Env(cfg.GitHub.TokenEnv)
	ghc := gh.New(cfg.GitHub.APIURL, token, time.Duration(cfg.GitHub.RequestTimeout))
	h := &worker.Handler{Cfg: cfg, Store: db, GitHub: ghc}
	switch mode {
	case "api":
		srv := &http.Server{Addr: cfg.HTTP.Address, Handler: (&api.Server{Store: db}).Handler(), ReadTimeout: time.Duration(cfg.HTTP.ReadTimeout), WriteTimeout: time.Duration(cfg.HTTP.WriteTimeout)}
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.HTTP.ShutdownTimeout))
			defer cancel()
			_ = srv.Shutdown(shutdown)
		}()
		fmt.Println("API listening on", cfg.HTTP.Address)
		if e = srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
			fatal(e.Error())
		}
	case "worker", "analysis-worker":
		queues := map[string]int{"github": 5}
		if mode == "analysis-worker" {
			queues = map[string]int{"analysis": 5}
		}
		server := asynq.NewServer(asynq.RedisClientOpt{Addr: cfg.Redis.Address, Password: redisPassword, DB: cfg.Redis.DB}, asynq.Config{Concurrency: cfg.Queue.Concurrency, Queues: queues, RetryDelayFunc: func(n int, err error, task *asynq.Task) time.Duration {
			base := time.Duration(cfg.Queue.RetryDelay)
			if base <= 0 {
				base = 5 * time.Second
			}
			d := base * time.Duration(1<<min(n, 6))
			if d > 5*time.Minute {
				return 5 * time.Minute
			}
			return d
		}})
		if e = server.Run(h.Mux()); e != nil {
			fatal(e.Error())
		}
	case "dispatcher":
		d := dispatcher.New(db, q)
		fmt.Println("SQLite outbox dispatcher started")
		if e = d.Run(ctx); e != nil {
			fatal(e.Error())
		}
	case "scheduler":
		// Schedule durable requests in SQLite; Redis delivery is handled only by dispatcher.
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			now := time.Now().UTC()
			if now.Minute() == 0 && now.Hour()%6 == 3 {
				bucket := now.Format("2006010215")
				for _, r := range cfg.GitHub.Repos {
					p := queue.GitHubSyncPayload{Owner: r.Owner, Repo: r.Name, Branch: r.Branch, Profile: r.Profile}
					payload, er := json.Marshal(p)
					if er != nil {
						continue
					}
					id, er := store.NewJobID()
					if er != nil {
						continue
					}
					key := "scheduler:github:" + r.Owner + "/" + r.Name + ":" + bucket
					er = db.AcceptJob(ctx, id, queue.TaskGitHubSync, string(payload), key, "scheduler", r.Owner+"/"+r.Name)
					if er != nil {
						fmt.Fprintln(os.Stderr, r.Owner+"/"+r.Name+":", er)
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	case "telegram":
		if !cfg.Telegram.Enabled {
			fatal("telegram.enabled is false")
		}
		t := config.Env(cfg.Telegram.TokenEnv)
		if t == "" {
			fatal("telegram bot token environment variable is empty")
		}
		if e = telegram.New(t, cfg, q, db).Run(ctx); e != nil {
			fatal(e.Error())
		}
	case "sync-all":
		for _, r := range cfg.GitHub.Repos {
			p := queue.GitHubSyncPayload{Owner: r.Owner, Repo: r.Name, Branch: r.Branch, Profile: r.Profile}
			payload, er := json.Marshal(p)
			if er != nil {
				fmt.Fprintln(os.Stderr, r.Owner+"/"+r.Name+":", er)
				continue
			}
			id, er := store.NewJobID()
			if er == nil {
				er = db.AcceptJob(ctx, id, queue.TaskGitHubSync, string(payload), "sync-all:"+r.Owner+"/"+r.Name+":"+id, "cli", r.Owner+"/"+r.Name)
			}
			if er != nil {
				fmt.Fprintln(os.Stderr, r.Owner+"/"+r.Name+":", er)
			} else {
				fmt.Println(r.Owner+"/"+r.Name+" accepted", id)
			}
		}
	default:
		fatal("unknown mode: " + mode)
	}
}
func fatal(s string) { fmt.Fprintln(os.Stderr, s); os.Exit(1) }
func healthcheck() {
	u := flag.String("url", "http://127.0.0.1:8097/healthz", "health URL")
	_ = flag.CommandLine.Parse(os.Args[2:])
	c := http.Client{Timeout: 3 * time.Second}
	r, e := c.Get(*u)
	if e != nil {
		os.Exit(1)
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		os.Exit(1)
	}
}
