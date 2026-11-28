package main

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/mahn-ke/reports-by-vincent/app/recommend"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed help/*.md
var helpFS embed.FS

var md = goldmark.New(goldmark.WithExtensions(extension.Table))

type helpArticle struct {
	Slug, Title string
}

type helpPageData struct {
	Articles   []helpArticle
	Title      string
	Body       template.HTML
	References []recommend.Reference
	Catalogue  []recommend.CatalogueEntry
}

var helpTitleRE = regexp.MustCompile(`(?m)^# (.+)$`)

func helpArticles() []helpArticle {
	entries, _ := helpFS.ReadDir("help")
	var out []helpArticle
	for _, e := range entries {
		slug := strings.TrimSuffix(e.Name(), ".md")
		raw, _ := helpFS.ReadFile("help/" + e.Name())
		title := slug
		if m := helpTitleRE.FindSubmatch(raw); m != nil {
			title = string(m[1])
		}
		out = append(out, helpArticle{Slug: slug, Title: title})
	}
	return out
}

func (a *App) handleHelpIndex(w http.ResponseWriter, r *http.Request) {
	renderTemplate(w, "help", helpPageData{Articles: helpArticles(), Title: "Help"})
}

func (a *App) handleHelp(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "recommendations" {
		renderTemplate(w, "help", helpPageData{Title: "All recommendations", Catalogue: recommend.Catalogue})
		return
	}
	if slug == "references" {
		renderTemplate(w, "help", helpPageData{Title: "References", References: recommend.References})
		return
	}
	if strings.ContainsAny(slug, "/.\\") {
		http.NotFound(w, r)
		return
	}
	raw, err := helpFS.ReadFile("help/" + slug + ".md")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var buf bytes.Buffer
	if err := md.Convert(raw, &buf); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	title := slug
	if m := helpTitleRE.FindSubmatch(raw); m != nil {
		title = string(m[1])
	}
	// The articles are our own embedded files, so their HTML is trusted.
	renderTemplate(w, "help", helpPageData{Title: title, Body: template.HTML(buf.String())})
}
