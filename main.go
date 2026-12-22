// Command packaging-specification-library keeps controlled specifications of
// packaging components: dimensions, materials, suppliers and pack formats.
package main

import (
	"log"

	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/handlers"
	"zenvosoft.com/packaging-specification-library/internal/platform/auth"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
	"zenvosoft.com/packaging-specification-library/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Packaging Library",
		Tagline:   "One valid specification for every bottle, label, carton and case, known to everyone who makes, buys or checks it.",
		Accent:    "#0b6e4f",
		Port:      8103,
		RoleNames: map[string]string{auth.Operator: "Technologist", auth.Supervisor: "Approver"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Components", Path: "/components", Role: auth.Viewer},
			{Label: "Revisions", Path: "/specs", Role: auth.Viewer},
			{Label: "Pack formats", Path: "/formats", Role: auth.Viewer},
			{Label: "Lot checks", Path: "/checks", Role: auth.Viewer},
			{Label: "Supply status", Path: "/sources", Role: auth.Viewer},
			{Label: "Packaging material", Path: "/reports/material", Role: auth.Viewer},
			{Label: "Materials", Path: "/materials", Role: auth.Viewer},
			{Label: "Suppliers", Path: "/suppliers", Role: auth.Viewer},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
