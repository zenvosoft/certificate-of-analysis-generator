// Command certificate-of-analysis-generator turns laboratory results into
// certificates of analysis for each customer and delivery.
package main

import (
	"log"

	"zenvosoft.com/certificate-of-analysis-generator/internal/domain"
	"zenvosoft.com/certificate-of-analysis-generator/internal/handlers"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/auth"
	"zenvosoft.com/certificate-of-analysis-generator/internal/platform/web"
	"zenvosoft.com/certificate-of-analysis-generator/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Certificate of Analysis Generator",
		Tagline: "Issue test certificates from lab results",
		Accent:  "#6d28d9",
		Port:    8061,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Lab analyst",
			auth.Supervisor: "Quality approver",
		},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Certificates", Path: "/certificates", Role: auth.Viewer},
			{Label: "Find a lot", Path: "/find", Role: auth.Viewer},
			{Label: "Lots", Path: "/lots", Role: auth.Viewer},
			{Label: "Import results", Path: "/import", Role: auth.Operator},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Tests and methods", Path: "/tests", Role: auth.Viewer},
			{Label: "Customers", Path: "/customers", Role: auth.Viewer},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
