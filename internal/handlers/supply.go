package handlers

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
)

var sourceStates = []web.Option{
	{Value: "ready", Label: "Ready to order"},
	{Value: "confirm", Label: "Must confirm the revision"},
	{Value: domain.SourceTrial, Label: "Trial"},
	{Value: domain.SourceSuspended, Label: "Suspended"},
}

type sourceListPage struct {
	F      *web.Form
	Rows   []domain.SourceRow
	Pager  web.Pager
	States []web.Option
	Export string
}

func (s *server) sourceList(c *web.Ctx) error {
	rows, err := s.svc.Sources(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := sourceListPage{F: filters(c, "q", "state"), States: sourceStates, Export: exportLink(c, "/sources/export.csv")}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("sources", "Supply status", d)
}

func (s *server) sourceExport(c *web.Ctx) error {
	rows, err := s.svc.Sources(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		rev := ""
		if r.Current.ID != 0 {
			rev = whole(r.Current.Number)
		}
		out = append(out, []string{
			r.Component.Code, r.Component.Name, r.Supplier.Code, r.Supplier.Name, r.ItemNumber, rev, yesNo(r.Confirmed),
			r.StatusText(), whole(r.LeadDays), whole(r.MinOrder), web.FormatFloat(r.Price),
		})
	}
	return c.CSV("supply-status.csv", []string{
		"component", "name", "supplier", "supplier_name", "supplier_item", "revision", "confirmed", "status", "lead_days", "minimum_order", "price_per_1000",
	}, out)
}

type sourcePage struct {
	domain.SourceView
	F     *web.Form
	Open  []web.Option // revisions the supplier can still confirm
	Today string
}

func (s *server) sourceView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SourceByID(id)
	if err != nil {
		return err
	}
	d := sourcePage{SourceView: v, F: web.NewForm(nil), Today: web.FormatDate(domain.Today())}
	if v.Current.ID != 0 && !v.Confirmed {
		d.Open = append(d.Open, web.Option{Value: web.IDString(v.Current.ID), Label: v.Current.Rev() + ", in force"})
	}
	if v.Next.ID != 0 && !v.NextKnown {
		d.Open = append(d.Open, web.Option{Value: web.IDString(v.Next.ID), Label: v.Next.Rev() + ", from " + web.FormatDate(v.Next.EffectiveFrom)})
	}
	return c.Render("source", v.Supplier.Name+" for "+v.Component.Code, d)
}

type sourceFormPage struct {
	recordForm
	Component domain.Component
	Suppliers []web.Option
	Source    domain.SourceView
}

func readSource(f *web.Form) domain.Source {
	return domain.Source{
		ItemNumber: f.Text("item_number", "Supplier's item number", 60, false),
		LeadDays:   f.Int("lead_days", "Lead time", 0, 730, false),
		MinOrder:   f.Int("min_order", "Minimum order", 0, 1_000_000_000, false),
		Price:      f.Float("price", "Price per 1,000", 0, 1e9, false),
	}
}

func (s *server) sourceNewPage(c *web.Ctx, f *web.Form) (sourceFormPage, error) {
	id, err := c.PathID()
	if err != nil {
		return sourceFormPage{}, err
	}
	comp, err := s.svc.ComponentByID(id)
	if err != nil {
		return sourceFormPage{}, err
	}
	d := sourceFormPage{Component: comp.Component}
	d.recordForm = recordForm{F: f, Title: "Add supplier for " + comp.Code, Action: path("/components/%d/suppliers/new", id), Back: path("/components/%d", id), New: true}
	list, err := s.svc.Suppliers("", true)
	for _, x := range list {
		d.Suppliers = append(d.Suppliers, web.Option{Value: web.IDString(x.ID), Label: x.Label()})
	}
	return d, err
}

func (s *server) sourceNew(c *web.Ctx) error {
	d, err := s.sourceNewPage(c, web.NewForm(nil))
	if err != nil {
		return err
	}
	return c.Render("source_form", d.Title, d)
}

func (s *server) sourceCreate(c *web.Ctx) error {
	f := c.Form()
	d, err := s.sourceNewPage(c, f)
	if err != nil {
		return err
	}
	in := readSource(f)
	in.ComponentID = d.Component.ID
	f.Choice("supplier_id", "Supplier", d.Suppliers, true)
	in.SupplierID = f.ID("supplier_id", "Supplier", true)
	return submit(c, f, "Supplier added on trial. It becomes ready after its confirmation and an accepted lot.", func() (string, error) {
		id, err := s.svc.SaveSource(c.Actor(), 0, in)
		return path("/sources/%d", id), err
	}, func() error { return c.RenderInvalid("source_form", d.Title, d) })
}

func (s *server) sourceFormEdit(c *web.Ctx, f *web.Form) (sourceFormPage, error) {
	id, err := c.PathID()
	if err != nil {
		return sourceFormPage{}, err
	}
	v, err := s.svc.SourceByID(id)
	if err != nil {
		return sourceFormPage{}, err
	}
	if f == nil {
		f = web.NewForm(map[string]string{
			"item_number": v.ItemNumber, "lead_days": whole(v.LeadDays), "min_order": whole(v.MinOrder), "price": web.FormatFloat(v.Price),
		})
	}
	d := sourceFormPage{Component: v.Component, Source: v}
	d.recordForm = newForm(f, "supply data", "/sources", id)
	return d, nil
}

func (s *server) sourceEdit(c *web.Ctx) error {
	d, err := s.sourceFormEdit(c, nil)
	if err != nil {
		return err
	}
	return c.Render("source_form", d.Title, d)
}

func (s *server) sourceUpdate(c *web.Ctx) error {
	f := c.Form()
	d, err := s.sourceFormEdit(c, f)
	if err != nil {
		return err
	}
	in := readSource(f)
	return submit(c, f, "Supply data saved.", func() (string, error) {
		id, err := s.svc.SaveSource(c.Actor(), d.Source.ID, in)
		return path("/sources/%d", id), err
	}, func() error { return c.RenderInvalid("source_form", d.Title, d) })
}

func (s *server) sourceConfirm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	specID := f.ID("spec_id", "Revision", true)
	person := f.Text("person", "Confirmed by", 100, true)
	date := f.Date("date", "Date", true)
	return act(c, f, path("/sources/%d", id), "Confirmation recorded.", func() error { return s.svc.Confirm(c.Actor(), id, specID, person, date) })
}

func (s *server) sourceApprove(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, c.Form(), path("/sources/%d", id), "Supplier approved.", func() error { return s.svc.ApproveSource(c.Actor(), id) })
}

func (s *server) sourceSuspend(c *web.Ctx) error {
	return s.withReason(c, "/sources/%d", "Supplier suspended for this component.", s.svc.SuspendSource)
}

func (s *server) sourceReopen(c *web.Ctx) error {
	return s.withReason(c, "/sources/%d", "Supplier is on trial again.", s.svc.ReopenSource)
}

var resultOptions = []web.Option{
	{Value: domain.CheckAccepted, Label: "Accepted"},
	{Value: domain.CheckRejected, Label: "Rejected"},
	{Value: domain.CheckConcession, Label: "Accepted by concession"},
}

func (s *server) checks(c *web.Ctx) ([]domain.CheckRow, error) {
	return s.svc.Checks(c.Query("q"), c.Query("result"), queryDate(c, "from"), dayAfter(queryDate(c, "to")))
}

type checkListPage struct {
	F       *web.Form
	Rows    []domain.CheckRow
	Pager   web.Pager
	Results []web.Option
	Export  string
}

func (s *server) checkList(c *web.Ctx) error {
	rows, err := s.checks(c)
	if err != nil {
		return err
	}
	d := checkListPage{F: filters(c, "q", "result", "from", "to"), Results: resultOptions, Export: exportLink(c, "/checks/export.csv")}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("checks", "Lot checks", d)
}

func (s *server) checkExport(c *web.Ctx) error {
	rows, err := s.checks(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			stamp(r.CreatedAt), r.Component.Code, whole(r.Spec.Number), r.Supplier.Code, r.Lot, r.Result, yesNo(r.CriticalFail), r.By, r.Note, r.DecidedBy, r.DecisionNote,
		})
	}
	return c.CSV("lot-checks.csv", []string{
		"time_utc", "component", "revision", "supplier", "lot", "result", "critical_out", "checked_by", "note", "decided_by", "decision",
	}, out)
}

func (s *server) checkView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.CheckByID(id)
	if err != nil {
		return err
	}
	return c.Render("check", fmt.Sprintf("Check %d", id), v)
}

func (s *server) checkConcede(c *web.Ctx) error {
	return s.withReason(c, "/checks/%d", "Lot accepted by concession.", s.svc.Concede)
}

type checkFormPage struct {
	F         *web.Form
	Component domain.Component
	Spec      domain.SpecView
	Suppliers []web.Option
}

// Field is the form field of a dimension.
func (checkFormPage) Field(d domain.Dimension) string { return path("dim_%d", d.ID) }

func (s *server) checkPage(c *web.Ctx, f *web.Form) (checkFormPage, error) {
	d := checkFormPage{F: f}
	id, err := c.PathID()
	if err != nil {
		return d, err
	}
	v, err := s.svc.ComponentByID(id)
	if err != nil {
		return d, err
	}
	d.Component = v.Component
	if v.Current.ID != 0 {
		if d.Spec, err = s.svc.SpecByID(v.Current.ID); err != nil {
			return d, err
		}
	}
	for _, r := range v.Supply {
		if r.Status != domain.SourceSuspended {
			d.Suppliers = append(d.Suppliers, web.Option{Value: web.IDString(r.SupplierID), Label: r.Supplier.Label()})
		}
	}
	return d, nil
}

func (s *server) checkNew(c *web.Ctx) error {
	d, err := s.checkPage(c, web.NewForm(map[string]string{"supplier_id": c.Query("supplier")}))
	if err != nil {
		return err
	}
	return c.Render("check_form", "Check a lot", d)
}

// readValues splits "210.2 210.4; 209.9" into numbers. Commas are refused,
// because 210,2 could mean one value or two.
func readValues(f *web.Form, field, label string) []float64 {
	text := f.Get(field)
	if strings.Contains(text, ",") {
		f.Fail(field, label+": write a decimal point, and separate values with spaces.")
		return nil
	}
	var out []float64
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ';' || r == '\n' || r == '\r' || r == '\t' }) {
		v, err := strconv.ParseFloat(w, 64)
		if err != nil || math.IsNaN(v) || math.Abs(v) > 1e9 {
			f.Fail(field, fmt.Sprintf("%s: %q is not a number.", label, w))
			return nil
		}
		out = append(out, v)
	}
	return out
}

func (s *server) checkCreate(c *web.Ctx) error {
	f := c.Form()
	d, err := s.checkPage(c, f)
	if err != nil {
		return err
	}
	in := domain.CheckInput{
		ComponentID: d.Component.ID,
		SupplierID:  f.ID("supplier_id", "Supplier", true),
		Lot:         f.Text("lot", "Lot", 40, true),
		Note:        f.Text("note", "Note", 300, false),
		Values:      make(map[string][]float64),
	}
	for _, x := range d.Spec.Dimensions {
		if list := readValues(f, d.Field(x), x.Name); len(list) > 0 {
			in.Values[strings.ToLower(x.Name)] = list
		}
	}
	return submit(c, f, "Check recorded.", func() (string, error) {
		id, _, err := s.svc.RecordCheck(c.Actor(), in)
		return path("/checks/%d", id), err
	}, func() error { return c.RenderInvalid("check_form", "Check a lot", d) })
}
