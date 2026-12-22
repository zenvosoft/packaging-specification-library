// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/platform/auth"
	"zenvosoft.com/packaging-specification-library/internal/platform/fault"
	"zenvosoft.com/packaging-specification-library/internal/platform/store"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
)

type server struct {
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)

	app.Page("GET /components", auth.Viewer, s.componentList)
	app.Page("GET /components/export.csv", auth.Viewer, s.componentExport)
	app.Page("GET /components/new", auth.Operator, s.componentNew)
	app.Page("POST /components/new", auth.Operator, s.componentCreate)
	app.Page("GET /components/{id}", auth.Viewer, s.componentView)
	app.Page("GET /components/{id}/edit", auth.Operator, s.componentEdit)
	app.Page("POST /components/{id}/edit", auth.Operator, s.componentUpdate)
	app.Page("POST /components/{id}/revise", auth.Operator, s.componentRevise)
	app.Page("GET /components/{id}/suppliers/new", auth.Operator, s.sourceNew)
	app.Page("POST /components/{id}/suppliers/new", auth.Operator, s.sourceCreate)
	app.Page("GET /components/{id}/check", auth.Operator, s.checkNew)
	app.Page("POST /components/{id}/check", auth.Operator, s.checkCreate)

	app.Page("GET /specs", auth.Viewer, s.specList)
	app.Page("GET /specs/{id}", auth.Viewer, s.specView)
	app.Page("GET /specs/{id}/edit", auth.Operator, s.specEdit)
	app.Page("POST /specs/{id}/edit", auth.Operator, s.specUpdate)
	app.Page("GET /specs/{id}/compare", auth.Viewer, s.specCompare)
	app.Page("GET /specs/{id}/dimensions.csv", auth.Viewer, s.dimensionExport)
	app.Page("GET /specs/{id}/import", auth.Operator, s.importForm)
	app.Page("POST /specs/{id}/import", auth.Operator, s.importSave)
	app.Page("POST /specs/{id}/dimensions", auth.Operator, s.dimensionSet)
	app.Page("POST /specs/{id}/dimensions/{line}/delete", auth.Operator, s.dimensionRemove)
	app.Page("POST /specs/{id}/layers", auth.Operator, s.layerSet)
	app.Page("POST /specs/{id}/layers/{line}/delete", auth.Operator, s.layerRemove)
	app.Page("POST /specs/{id}/submit", auth.Operator, s.specSubmit)
	app.Page("POST /specs/{id}/approve", auth.Supervisor, s.specApprove)
	app.Page("POST /specs/{id}/return", auth.Supervisor, s.specReturn)
	app.Page("POST /specs/{id}/withdraw", auth.Operator, s.specWithdraw)

	app.Page("GET /sources", auth.Viewer, s.sourceList)
	app.Page("GET /sources/export.csv", auth.Viewer, s.sourceExport)
	app.Page("GET /sources/{id}", auth.Viewer, s.sourceView)
	app.Page("GET /sources/{id}/edit", auth.Operator, s.sourceEdit)
	app.Page("POST /sources/{id}/edit", auth.Operator, s.sourceUpdate)
	app.Page("POST /sources/{id}/confirm", auth.Operator, s.sourceConfirm)
	app.Page("POST /sources/{id}/approve", auth.Supervisor, s.sourceApprove)
	app.Page("POST /sources/{id}/suspend", auth.Supervisor, s.sourceSuspend)
	app.Page("POST /sources/{id}/reopen", auth.Supervisor, s.sourceReopen)

	app.Page("GET /checks", auth.Viewer, s.checkList)
	app.Page("GET /checks/export.csv", auth.Viewer, s.checkExport)
	app.Page("GET /checks/{id}", auth.Viewer, s.checkView)
	app.Page("POST /checks/{id}/concession", auth.Supervisor, s.checkConcede)

	app.Page("GET /formats", auth.Viewer, s.formatList)
	app.Page("GET /formats/new", auth.Operator, s.formatNew)
	app.Page("POST /formats/new", auth.Operator, s.formatCreate)
	app.Page("GET /formats/{id}", auth.Viewer, s.formatView)
	app.Page("GET /formats/{id}/edit", auth.Operator, s.formatEdit)
	app.Page("POST /formats/{id}/edit", auth.Operator, s.formatUpdate)
	app.Page("POST /formats/{id}/lines", auth.Operator, s.formatLineSet)
	app.Page("POST /formats/{id}/lines/{line}/delete", auth.Operator, s.formatLineRemove)
	app.Page("GET /reports/material", auth.Viewer, s.materialReport)
	app.Page("GET /reports/material/export.csv", auth.Viewer, s.materialReportExport)

	app.Page("GET /materials", auth.Viewer, s.materialList)
	app.Page("GET /materials/new", auth.Operator, s.materialNew)
	app.Page("POST /materials/new", auth.Operator, s.materialCreate)
	app.Page("GET /materials/{id}", auth.Viewer, s.materialView)
	app.Page("GET /materials/{id}/edit", auth.Operator, s.materialEdit)
	app.Page("POST /materials/{id}/edit", auth.Operator, s.materialUpdate)

	app.Page("GET /suppliers", auth.Viewer, s.supplierList)
	app.Page("GET /suppliers/new", auth.Operator, s.supplierNew)
	app.Page("POST /suppliers/new", auth.Operator, s.supplierCreate)
	app.Page("GET /suppliers/{id}", auth.Viewer, s.supplierView)
	app.Page("GET /suppliers/{id}/edit", auth.Operator, s.supplierEdit)
	app.Page("POST /suppliers/{id}/edit", auth.Operator, s.supplierUpdate)

	app.API("GET /api/v1/components", auth.Viewer, s.apiComponents)
	app.API("GET /api/v1/components/{code}/spec", auth.Viewer, s.apiSpec)
	app.API("GET /api/v1/formats", auth.Viewer, s.apiFormats)
	app.API("POST /api/v1/checks", auth.Operator, s.apiCheckCreate)
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.DashboardData()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

// recordForm is the data of a simple add or edit page.
type recordForm struct {
	F      *web.Form
	Title  string
	Action string
	Back   string
	New    bool
}

// newForm describes the form that adds a record at base/new or edits base/id.
func newForm(f *web.Form, noun, base string, id int64) recordForm {
	if id == 0 {
		return recordForm{F: f, Title: "Add " + noun, Action: base + "/new", Back: base, New: true}
	}
	at := fmt.Sprintf("%s/%d", base, id)
	return recordForm{F: f, Title: "Edit " + noun, Action: at + "/edit", Back: at}
}

// submit runs save when the form is valid. It then goes to the address that
// save returned, or shows the form again with the errors.
func submit(c *web.Ctx, f *web.Form, message string, save func() (string, error), again func() error) error {
	if f.OK() {
		to, err := save()
		if err == nil {
			return c.Redirect(to, "ok", message)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return again()
}

// act finishes a small form without its own page. Errors are shown on the page
// the form came from.
func act(c *web.Ctx, f *web.Form, to, message string, do func() error) error {
	if !f.OK() {
		messages := make([]string, 0, len(f.Errors))
		for _, m := range f.Errors {
			messages = append(messages, m)
		}
		sort.Strings(messages)
		return fault.Invalid("", "%s", messages[0])
	}
	if err := do(); err != nil {
		return err
	}
	return c.Redirect(to, "ok", message)
}

func lineID(c *web.Ctx) (int64, error) {
	id, err := strconv.ParseInt(c.R.PathValue("line"), 10, 64)
	if err != nil || id < 1 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

// queryDate reads a local calendar date from the address, or the zero time.
func queryDate(c *web.Ctx, name string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// dayAfter turns an inclusive end date into an exclusive limit.
func dayAfter(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.AddDate(0, 0, 1)
}

// filters prefills a filter form from the address.
func filters(c *web.Ctx, names ...string) *web.Form {
	v := make(map[string]string, len(names))
	for _, n := range names {
		v[n] = c.Query(n)
	}
	return web.NewForm(v)
}

func exportLink(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// stamp formats a time for exports and the API; zero gives "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func fixed(v float64, digits int) string { return strconv.FormatFloat(v, 'f', digits, 64) }

func path(format string, id int64) string { return fmt.Sprintf(format, id) }

func optionLabel(options []web.Option, value string) string {
	for _, o := range options {
		if o.Value == value {
			return o.Label
		}
	}
	return value
}
