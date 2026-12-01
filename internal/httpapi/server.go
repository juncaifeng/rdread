package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/juncaifeng/rdread/internal/core"
	"github.com/juncaifeng/rdread/internal/store"
	"github.com/juncaifeng/rdread/internal/version"
	"github.com/juncaifeng/rdread/web"
)

type server struct {
	svc *core.Service
}

// New 构建 HTTP 路由：REST + 内嵌 WebUI。
func New(svc *core.Service) http.Handler {
	s := &server{svc: svc}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /api/stats", s.stats)
	mux.HandleFunc("GET /api/sources", s.listSources)
	mux.HandleFunc("GET /api/posts", s.listPosts)
	mux.HandleFunc("GET /api/posts/{id}", s.getPost)
	mux.HandleFunc("POST /api/posts/{id}/read", s.markRead)
	mux.HandleFunc("GET /api/runs", s.listRuns)
	mux.Handle("GET /", s.static())

	return mux
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": version.Version,
	})
}

func (s *server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.Stats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) listSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.svc.ListSources(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if sources == nil {
		sources = []*store.Source{}
	}
	writeJSON(w, http.StatusOK, sources)
}

func (s *server) listPosts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.PostFilter{
		Subreddit: q.Get("subreddit"),
		Unread:    q.Get("unread") == "1" || q.Get("unread") == "true",
		Starred:   q.Get("starred") == "1" || q.Get("starred") == "true",
		Query:     q.Get("q"),
		Limit:     atoiDefault(q.Get("limit"), 20),
		Offset:    atoiDefault(q.Get("offset"), 0),
	}

	posts, err := s.svc.ListPosts(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	if posts == nil {
		posts = []*store.Post{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"posts": posts})
}

func (s *server) getPost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少帖子 ID"})
		return
	}
	p, err := s.svc.GetPost(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) markRead(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Read *bool `json:"read"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON"})
		return
	}
	read := true
	if body.Read != nil {
		read = *body.Read
	}
	if err := s.svc.MarkRead(r.Context(), id, read); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "read": read})
}

func (s *server) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.svc.RecentRuns(r.Context(), atoiDefault(r.URL.Query().Get("limit"), 20))
	if err != nil {
		s.fail(w, err)
		return
	}
	if runs == nil {
		runs = []store.Run{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// static 提供内嵌前端；/api 下未匹配的路径返回 JSON 404 而不是 HTML。
func (s *server) static() http.Handler {
	files := http.FileServer(http.FS(web.FS()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "接口不存在"})
			return
		}
		files.ServeHTTP(w, r)
	})
}

func (s *server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	slog.Error("接口处理失败", "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("写响应失败", "err", err)
	}
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}
