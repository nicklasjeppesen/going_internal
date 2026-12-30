package inertiajs

import (
	"embed"
	"fmt"
	fub "io/fs"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	constants "github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/internal/assets"
)

func ViewRoter(router *http.ServeMux, embeddedFiles embed.FS) {

	router.Handle("/", assets.Handler(http.Dir("view/public")))

	// In development, proxy requests to Vite dev server
	if os.Getenv(constants.App_env) == constants.Dev {
		fmt.Println("Working in dev environment!")
		viteURL, err := url.Parse("http://localhost:5173")
		if err != nil {
			log.Fatal("Could not parse Vite dev server url:", err)
		}

		proxy := httputil.NewSingleHostReverseProxy(viteURL)

		originalDirector := proxy.Director
		proxy.Director = func(req *http.Request) {
			originalDirector(req)
			req.URL.Path = strings.TrimPrefix(req.URL.Path, "/src/assets")
			req.URL.Path = "/src/assets" + req.URL.Path
		}

		// Proxy /src/assets/*
		router.Handle("GET /src/assets/", http.StripPrefix("/src/assets", proxy))
	}

	content, _err := fub.Sub(embeddedFiles, "public/assets")
	if _err != nil {
		log.Fatal(_err)
	}
	router.Handle("GET /assets/", http.StripPrefix("/assets/", assets.Handler(http.FS(content))))

}
