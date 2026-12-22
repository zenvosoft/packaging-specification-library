package handlers

import (
	"fmt"
	"strconv"
	"strings"

	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
)

var specStates = []web.Option{
	{Value: domain.SpecDraft, Label: "Draft"},
	{Value: domain.SpecReview, Label: "In review"},
	{Value: domain.StateScheduled, Label: "Approved, not yet in force"},
	{Value: domain.StateCurrent, Label: "In force"},
	{Value: domain.StateSuperseded, Label: "Superseded"},
	{Value: domain.SpecWithdrawn, Label: "Withdrawn"},
}

type specListPage struct {
	F      *web.Form
	Rows   []domain.SpecRow
	Pager  web.Pager
	States []web.Option
}

func (s *server) specList(c *web.Ctx) error {
	rows, err := s.svc.Specs(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := specListPage{F: filters(c, "q", "state"), States: specStates}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("specs", "Revisions", d)
}

var modeOptions = []web.Option{
	{Value: domain.ByGrammage, Label: "Grammage, g/m²"},
	{Value: domain.ByThickness, Label: "Thickness, µm"},
	{Value: domain.ByWeight, Label: "Weight per piece, g"},
}

type specPage struct {
	domain.SpecView
	Materials []web.Option
	Modes     []web.Option
	NextPos   int64
	Today     string
}

// FamilyName is the material family in words.
func (specPage) FamilyName(key string) string { return optionLabel(familyOptions, key) }

func (s *server) specView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SpecByID(id)
	if err != nil {
		return err
	}
	d := specPage{SpecView: v, Modes: modeOptions, NextPos: 1, Today: web.FormatDate(domain.Today())}
	for _, l := range v.Structure {
		d.NextPos = max(d.NextPos, l.Position+1)
	}
	if v.Editable() {
		list, err := s.svc.Materials("", true)
		if err != nil {
			return err
		}
		for _, m := range list {
			d.Materials = append(d.Materials, web.Option{Value: web.IDString(m.ID), Label: m.Label()})
		}
	}
	return c.Render("spec", v.Component.Code+" "+v.Rev(), d)
}

type specFormPage struct {
	recordForm
	Spec domain.SpecView
}

func (s *server) specForm(c *web.Ctx) (domain.SpecView, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.SpecView{}, err
	}
	return s.svc.SpecByID(id)
}

func (s *server) specEdit(c *web.Ctx) error {
	v, err := s.specForm(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{
		"change": v.Change, "drawing": v.Drawing, "storage": v.Storage, "shelf_months": whole(v.ShelfMonths), "notes": v.Notes,
	})
	return c.Render("spec_form", "Edit revision", specFormPage{recordForm: newForm(f, "revision", "/specs", v.ID), Spec: v})
}

func (s *server) specUpdate(c *web.Ctx) error {
	v, err := s.specForm(c)
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.Spec{
		Change:      f.Text("change", "Reason for the change", 500, true),
		Drawing:     f.Text("drawing", "Drawing", 120, false),
		Storage:     f.Text("storage", "Storage conditions", 200, false),
		ShelfMonths: f.Int("shelf_months", "Shelf life", 0, 600, false),
		Notes:       f.Text("notes", "Notes", 2000, false),
	}
	return submit(c, f, "Revision saved.", func() (string, error) {
		return path("/specs/%d", v.ID), s.svc.UpdateSpec(c.Actor(), v.ID, in)
	}, func() error {
		return c.RenderInvalid("spec_form", "Edit revision", specFormPage{recordForm: newForm(f, "revision", "/specs", v.ID), Spec: v})
	})
}

type comparePage struct {
	domain.Comparison
	F       *web.Form
	Choices []web.Option
}

// specCompare compares a revision with ?with=ID, or with the one before it.
func (s *server) specCompare(c *web.Ctx) error {
	v, err := s.specForm(c)
	if err != nil {
		return err
	}
	with, _ := strconv.ParseInt(c.Query("with"), 10, 64)
	d := comparePage{}
	for _, o := range v.Others {
		d.Choices = append(d.Choices, web.Option{Value: web.IDString(o.ID), Label: o.Rev() + ", " + strings.ToLower(o.StateText())})
		if with == 0 && o.Number < v.Number {
			with = o.ID
		}
	}
	if with == 0 {
		return c.Redirect(path("/specs/%d", v.ID), "error", "There is no other revision to compare with.")
	}
	d.F = web.NewForm(map[string]string{"with": web.IDString(with)})
	if d.Comparison, err = s.svc.Compare(with, v.ID); err != nil {
		return err
	}
	return c.Render("spec_compare", "Compare revisions", d)
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// dimensionExport writes the same columns that the import reads.
func (s *server) dimensionExport(c *web.Ctx) error {
	v, err := s.specForm(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(v.Dimensions))
	for _, d := range v.Dimensions {
		out = append(out, []string{
			d.Name, d.Unit, web.FormatFloat(d.Nominal), web.FormatFloat(d.Minus), web.FormatFloat(d.Plus), d.Method, yesNo(d.Critical),
		})
	}
	return c.CSV(fmt.Sprintf("dimensions-%d-rev-%d.csv", v.ComponentID, v.Number), []string{
		"name", "unit", "nominal", "minus", "plus", "method", "critical",
	}, out)
}

func (s *server) importForm(c *web.Ctx) error {
	v, err := s.specForm(c)
	if err != nil {
		return err
	}
	return c.Render("spec_import", "Import dimensions", specFormPage{recordForm: recordForm{F: web.NewForm(nil)}, Spec: v})
}

func (s *server) importSave(c *web.Ctx) error {
	v, err := s.specForm(c)
	if err != nil {
		return err
	}
	f := c.Form()
	text := f.Get("table")
	if text == "" {
		raw, err := c.Upload("file")
		if err != nil {
			f.Absorb(err)
		}
		text = string(raw)
	}
	n := 0
	if f.OK() {
		if n, err = s.svc.ImportDimensions(c.Actor(), v.ID, text); err == nil {
			return c.Redirect(path("/specs/%d", v.ID), "ok", fmt.Sprintf("%d dimensions imported.", n))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("spec_import", "Import dimensions", specFormPage{recordForm: recordForm{F: f}, Spec: v})
}

func (s *server) dimensionSet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	d := domain.Dimension{
		Name:     f.Text("name", "Name", 60, true),
		Unit:     f.Text("unit", "Unit", 12, false),
		Nominal:  f.Float("nominal", "Nominal value", -1e6, 1e6, true),
		Minus:    f.Float("minus", "Lower tolerance", 0, 1e6, true),
		Plus:     f.Float("plus", "Upper tolerance", 0, 1e6, true),
		Method:   f.Text("method", "Test method", 80, false),
		Critical: f.Bool("critical"),
	}
	return act(c, f, path("/specs/%d", id), "Dimension saved.", func() error { return s.svc.SetDimension(c.Actor(), id, d) })
}

func (s *server) dimensionRemove(c *web.Ctx) error {
	return s.removeLine(c, "/specs/%d", "Dimension removed.", s.svc.RemoveDimension)
}

func (s *server) layerSet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	l := domain.Layer{
		Position:   f.Int("position", "Position", 1, 50, true),
		MaterialID: f.ID("material_id", "Material", true),
		Purpose:    f.Text("purpose", "Purpose", 60, false),
		Mode:       f.Choice("mode", "Given as", modeOptions, true),
		Value:      f.Float("value", "Amount", 0.0001, 1e6, true),
		Area:       f.Float("area", "Area", 0, 1e6, false),
	}
	return act(c, f, path("/specs/%d", id), "Material saved.", func() error { return s.svc.SetLayer(c.Actor(), id, l) })
}

func (s *server) layerRemove(c *web.Ctx) error {
	return s.removeLine(c, "/specs/%d", "Material removed.", s.svc.RemoveLayer)
}

func (s *server) removeLine(c *web.Ctx, back, message string, do func(actor string, id, line int64) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	line, err := lineID(c)
	if err != nil {
		return err
	}
	if err := do(c.Actor(), id, line); err != nil {
		return err
	}
	return c.Redirect(path(back, id), "ok", message)
}

func (s *server) specSubmit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, c.Form(), path("/specs/%d", id), "Submitted for review.", func() error { return s.svc.Submit(c.Actor(), id) })
}

func (s *server) specApprove(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	from := f.Date("effective", "Effective date", true)
	return act(c, f, path("/specs/%d", id), "Revision approved. Ask the suppliers to confirm it.", func() error { return s.svc.Approve(c.Actor(), id, from) })
}

// withReason runs an action that needs a written reason.
func (s *server) withReason(c *web.Ctx, back, message string, do func(actor string, id int64, reason string) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason := f.Text("reason", "Reason", 500, true)
	return act(c, f, path(back, id), message, func() error { return do(c.Actor(), id, reason) })
}

func (s *server) specReturn(c *web.Ctx) error {
	return s.withReason(c, "/specs/%d", "Sent back to the author.", s.svc.SendBack)
}

func (s *server) specWithdraw(c *web.Ctx) error {
	return s.withReason(c, "/specs/%d", "Revision withdrawn.", s.svc.Withdraw)
}
