package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/queue"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/store"
)

type Server struct {
	Store *store.Store
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /v1/repos", s.repos)
	mux.HandleFunc("POST /v1/repos/{owner}/{repo}/sync", s.syncRepo)
	return mux
}
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	write(w, 200, map[string]any{"status": "ok", "time": time.Now().UTC()})
}
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if e := s.Store.DB.PingContext(ctx); e != nil {
		write(w, 503, map[string]string{"status": "not_ready", "error": "database unavailable"})
		return
	}
	write(w, 200, map[string]string{"status": "ready", "queue": "durable_outbox"})
}
func (s *Server) repos(w http.ResponseWriter, r *http.Request) {
	rows, e := s.Store.DB.QueryContext(r.Context(), `SELECT owner,name,branch,profile,last_commit,last_synced_at FROM repositories ORDER BY owner,name`)
	if e != nil {
		write(w, 500, map[string]string{"error": "database query failed"})
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var owner, name, branch, profile, sha string
		var synced *string
		if e = rows.Scan(&owner, &name, &branch, &profile, &sha, &synced); e != nil {
			write(w, 500, map[string]string{"error": "database scan failed"})
			return
		}
		out = append(out, map[string]any{"owner": owner, "name": name, "branch": branch, "profile": profile, "last_commit": sha, "last_synced_at": synced})
	}
	write(w, 200, out)
}
func (s *Server) syncRepo(w http.ResponseWriter, r *http.Request) {
	owner, repo := r.PathValue("owner"), r.PathValue("repo")
	var branch, profile string
	e := s.Store.DB.QueryRowContext(r.Context(), `SELECT branch,profile FROM repositories WHERE owner=? AND name=?`, owner, repo).Scan(&branch, &profile)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	payload, e := json.Marshal(queue.GitHubSyncPayload{Owner: owner, Repo: repo, Branch: branch, Profile: profile})
	if e != nil {
		write(w, 500, map[string]string{"error": "unable to encode sync request"})
		return
	}
	id, e := store.NewJobID()
	if e != nil {
		write(w, 500, map[string]string{"error": "unable to allocate job ID"})
		return
	}
	key := fmt.Sprintf("api:github.sync:%s:%s:%s", owner, repo, id)
	if e = s.Store.AcceptJob(r.Context(), id, queue.TaskGitHubSync, string(payload), key, "api", owner+"/"+repo); e != nil {
		write(w, 503, map[string]string{"error": "unable to persist sync request"})
		return
	}
	write(w, 202, map[string]string{"status": "accepted", "job_id": id})
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
