// Package httpapi 提供 HTTP 接口与内嵌 WebUI。
//
// 里程碑 M1 起在 /api/* 挂载真实业务；当前仅健康检查与静态资源，
// 目的是让二进制具备可运行的最小闭环。
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/juncaifeng/rdread/internal/version"
	"github.com/juncaifeng/rdread/web"
)

// Handler 构建 HTTP 路由。
func Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"version": version.Version,
		})
	})

	// 前端静态资源；SPA 回退在 M1 接入真实路由时补齐。
	mux.Handle("GET /", http.FileServer(http.FS(web.FS())))

	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("写响应失败", "err", err)
	}
}
