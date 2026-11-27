package fixture

import (
	"context"
	"strings"
)

// DemoBase and DemoBranches are the arguments that reproduce the README
// example against the demo repository.
var (
	DemoBase     = "main"
	DemoBranches = []string{"feature/login", "feature/billing", "feature/docs"}
)

// DemoDescription explains each demo branch; demo-repo prints it.
var DemoDescription = [][2]string{
	{"main", "a small storefront: README, server/routes.go and two handlers"},
	{"feature/login", "adds a login route under \"// Accounts\" in server/routes.go"},
	{"feature/billing", "adds a checkout route under \"// Payments\" in the same file,\n                   and rewrites the README status line"},
	{"feature/docs", "adds docs/setup.md and rewrites the same README status line"},
}

const demoReadme = `# corner-shop

A small storefront: a product catalogue served over HTTP.

Status: catalogue only, there is no checkout yet.

## Run it

    go run ./server
`

const demoRoutes = `package main

import "net/http"

func routes() *http.ServeMux {
	mux := http.NewServeMux()

	// Catalogue
	mux.HandleFunc("GET /products", listProducts)
	mux.HandleFunc("GET /products/{id}", showProduct)

	// Accounts

	// Payments

	return mux
}
`

// Demo builds the demo repository in dir: three feature branches cut from
// main. feature/login and feature/billing edit different lines of
// server/routes.go, which Git merges cleanly; feature/billing and
// feature/docs rewrite the same README line, which conflicts; feature/login
// and feature/docs touch no common path. The content is invented for the
// demo. main is checked out at the end.
func Demo(ctx context.Context, dir string) (*Repo, error) {
	r, err := Init(ctx, dir)
	if err != nil {
		return nil, err
	}
	steps := []struct {
		branch string // "" stays on the current branch
		step   Step
	}{
		{"", Step{Msg: "Start the catalogue", Write: map[string]string{
			// Its own module, so a demo created inside a Go checkout stays
			// out of that checkout's ./... patterns.
			"go.mod":           "module example.com/corner-shop\n\ngo 1.26\n",
			"README.md":        demoReadme,
			"server/routes.go": demoRoutes,
			"server/main.go":   "package main\n\nimport \"net/http\"\n\nfunc main() {\n\thttp.ListenAndServe(\"127.0.0.1:8080\", routes())\n}\n",
			"server/catalogue.go": "package main\n\nimport \"net/http\"\n\n" +
				"func listProducts(w http.ResponseWriter, r *http.Request) {\n\tw.Write([]byte(\"[]\\n\"))\n}\n\n" +
				"func showProduct(w http.ResponseWriter, r *http.Request) {\n\thttp.NotFound(w, r)\n}\n",
		}}},
		{"feature/login", Step{Msg: "Add a login route", Write: map[string]string{
			"server/routes.go": replace(demoRoutes, "\t// Accounts\n", "\t// Accounts\n\tmux.HandleFunc(\"POST /login\", logIn)\n"),
			"server/login.go":  "package main\n\nimport \"net/http\"\n\nfunc logIn(w http.ResponseWriter, r *http.Request) {\n\thttp.Error(w, \"not implemented\", http.StatusNotImplemented)\n}\n",
		}}},
		{"feature/billing", Step{Msg: "Add a checkout route", Write: map[string]string{
			"server/routes.go":   replace(demoRoutes, "\t// Payments\n", "\t// Payments\n\tmux.HandleFunc(\"POST /checkout\", checkout)\n"),
			"server/checkout.go": "package main\n\nimport \"net/http\"\n\nfunc checkout(w http.ResponseWriter, r *http.Request) {\n\thttp.Error(w, \"payments are in sandbox mode\", http.StatusServiceUnavailable)\n}\n",
		}}},
		{"", Step{Msg: "Describe checkout in the README", Write: map[string]string{
			"README.md": replace(demoReadme, "Status: catalogue only, there is no checkout yet.", "Status: catalogue and checkout. Payments go to the sandbox gateway."),
		}}},
		{"feature/docs", Step{Msg: "Add setup notes", Write: map[string]string{
			"docs/setup.md": "# Setup\n\n1. Install Go.\n2. Run `go run ./server`.\n3. Open http://127.0.0.1:8080/products.\n",
			"README.md":     replace(demoReadme, "Status: catalogue only, there is no checkout yet.", "Status: catalogue only. Setup notes are in docs/setup.md."),
		}}},
	}
	for _, s := range steps {
		if s.branch != "" {
			if err := r.Branch(ctx, s.branch, "main"); err != nil {
				return nil, err
			}
		}
		if err := r.Apply(ctx, s.step); err != nil {
			return nil, err
		}
	}
	if err := r.Switch(ctx, "main"); err != nil {
		return nil, err
	}
	return r, nil
}

func replace(s, old, new string) string {
	if !strings.Contains(s, old) {
		panic("fixture: text to replace not found: " + old)
	}
	return strings.Replace(s, old, new, 1)
}
