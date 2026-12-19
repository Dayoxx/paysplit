package web

import (
	"bytes"
	"html/template"
	"log"
	"net/http"
	"path/filepath"

	"github.com/dayoxx/paysplit/internal/auth"
	"github.com/dayoxx/paysplit/internal/money"
)

// Page is everything a template can show.
type Page struct {
	Title     string
	Theme     string            // "landing" for the dark landing page, empty otherwise
	Active    string            // which top-bar link to highlight, for example "beneficiaries"
	Simulated bool              // true when payments run through the simulator
	User      *auth.User        // nil when logged out
	Error     string            // shown in an alert box
	Form      map[string]string // values to refill the form with after an error
	Data      any
}

// Renderer parses each page together with layout.html once, at startup.
type Renderer struct {
	pages     map[string]*template.Template
	Simulated bool
}

func NewRenderer(dir string) (*Renderer, error) {
	layout := filepath.Join(dir, "layout.html")
	files, err := filepath.Glob(filepath.Join(dir, "*.html"))
	if err != nil {
		return nil, err
	}

	funcs := template.FuncMap{"naira": money.FormatNaira, "percent": money.FormatPercent}
	r := &Renderer{pages: map[string]*template.Template{}}
	for _, f := range files {
		name := filepath.Base(f)
		if name == "layout.html" {
			continue
		}
		t, err := template.New("layout.html").Funcs(funcs).ParseFiles(layout, f)
		if err != nil {
			return nil, err
		}
		r.pages[name] = t
	}
	return r, nil
}

// Render writes into a buffer first, so a template error never sends half a page.
func (r *Renderer) Render(w http.ResponseWriter, status int, page string, p Page) {
	p.Simulated = r.Simulated // every page can show the "simulated payments" banner

	t, ok := r.pages[page]
	if !ok {
		log.Printf("render: unknown page %q", page)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", p); err != nil {
		log.Printf("render %s: %v", page, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}
