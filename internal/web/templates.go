// Package web serves the admin UI: login form and contact
// list/add/edit/delete pages - server-rendered html/template, vanilla
// CSS/JS. No build step, no CDN dependency, no JS framework.
package web

import (
	"embed"
	"html/template"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

// pages holds one fully-parsed *template.Template per page, keyed by
// page name. Parsed separately per page (not all together) because each
// page's own file defines a template named "content" - parsing them
// into one shared *template.Template would let the last one win instead
// of keeping each page's content distinct.
var pages = map[string]*template.Template{
	"login":         template.Must(template.ParseFS(templateFS, "templates/layout.html", "templates/login.html")),
	"contacts_list": template.Must(template.ParseFS(templateFS, "templates/layout.html", "templates/contacts_list.html")),
	"contact_form":  template.Must(template.ParseFS(templateFS, "templates/layout.html", "templates/contact_form.html")),
	"confirm_delete": template.Must(template.ParseFS(templateFS,
		"templates/layout.html", "templates/confirm_delete.html")),
}

func render(w http.ResponseWriter, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pages[page].ExecuteTemplate(w, "layout", data); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
