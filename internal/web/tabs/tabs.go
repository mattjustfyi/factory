// Package tabs holds the web app's pages, one for each tab, embedded in the
// binary so the image needs no files beside it.
//
// Each tab has its own folder of HTML, CSS and JavaScript, and shares only the
// title and the row of tabs (layout.html and layout.css). To add a tab, make
// its folder with an index.html that defines "head" and "content", and add it
// to the list below.
package tabs

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"path"
)

//go:embed layout.html layout.css */*
var files embed.FS

// tab is one page. Path is both its address and its folder.
type tab struct {
	Path, Name string
}

// all is the tabs in the order they're shown.
var all = []tab{
	{"factory-view", "Factory view"},
	{"data-hub", "Data hub"},
	{"factory-floor", "Factory floor"},
	{"audit", "Audit"},
}

// defaultTab is the one that opens first.
const defaultTab = "factory-view"

// Handler serves every tab's page and files. / goes to the default tab.
func Handler() http.Handler {
	mux := http.NewServeMux()
	// A temporary redirect, as browsers remember a permanent one and the
	// default tab will change.
	mux.Handle("GET /{$}", http.RedirectHandler("/"+defaultTab, http.StatusFound))
	mux.HandleFunc("GET /layout.css", serveFile("layout.css"))
	for _, t := range all {
		mux.HandleFunc("GET /"+t.Path, servePage(t))
		entries, err := files.ReadDir(t.Path)
		if err != nil {
			panic(err)
		}
		for _, e := range entries {
			// index.html is only part of a page, so it isn't served by itself.
			if e.Name() != "index.html" {
				name := path.Join(t.Path, e.Name())
				mux.HandleFunc("GET /"+name, serveFile(name))
			}
		}
	}
	return mux
}

// servePage puts a tab's content in the layout. That's done once, at startup,
// so a mistake in a template stops the web app there and not on a visit.
func servePage(open tab) http.HandlerFunc {
	layout := template.Must(template.ParseFS(files, "layout.html", open.Path+"/index.html"))
	var page bytes.Buffer
	err := layout.ExecuteTemplate(&page, "layout.html", struct {
		Tabs []tab
		Open tab
	}{all, open})
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page.Bytes())
	}
}

func serveFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, files, name)
	}
}
