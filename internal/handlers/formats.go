package handlers

import (
	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
)

type formatListPage struct {
	F     *web.Form
	Rows  []domain.FormatView
	Pager web.Pager
}

func (s *server) formatList(c *web.Ctx) error {
	rows, err := s.svc.Formats(c.Query("q"), c.Query("retired") == "on")
	if err != nil {
		return err
	}
	d := formatListPage{F: filters(c, "q", "retired")}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("formats", "Pack formats", d)
}

var perOptions = []web.Option{
	{Value: domain.PerUnit, Label: "per unit"},
	{Value: domain.PerCase, Label: "per case"},
	{Value: domain.PerPallet, Label: "per pallet"},
}

type formatPage struct {
	domain.FormatView
	F          *web.Form
	Per        []web.Option
	Components []domain.ComponentRow
	Points     []web.Point
}

func familyPoints(list []domain.FamilyWeight) []web.Point {
	out := make([]web.Point, 0, len(list))
	for _, f := range list {
		out = append(out, web.Point{Label: optionLabel(familyOptions, f.Family), Value: f.Grams, Text: fixed(f.Grams, 2) + " g"})
	}
	return out
}

func (s *server) formatView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FormatByID(id)
	if err != nil {
		return err
	}
	d := formatPage{FormatView: v, F: web.NewForm(map[string]string{"qty": "1", "per": domain.PerUnit}), Per: perOptions, Points: familyPoints(v.Families)}
	if d.Components, err = s.svc.Components(domain.ComponentFilter{}); err != nil {
		return err
	}
	return c.Render("format", v.Label(), d)
}

func (s *server) formatNew(c *web.Ctx) error {
	return c.Render("format_form", "Add pack format", newForm(web.NewForm(map[string]string{
		"pallet_length": "1200", "pallet_width": "800", "pallet_height": "144", "pallet_kg": "25",
	}), "pack format", "/formats", 0))
}

func (s *server) formatCreate(c *web.Ctx) error { return s.formatSave(c, 0) }

func (s *server) formatEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FormatByID(id)
	if err != nil {
		return err
	}
	n := web.FormatFloat
	return c.Render("format_form", "Edit pack format", newForm(web.NewForm(map[string]string{
		"sku": v.SKU, "name": v.Name, "net_grams": n(v.NetGrams), "annual_units": whole(v.AnnualUnits), "units_per_case": whole(v.UnitsPerCase),
		"case_length": n(v.CaseLength), "case_width": n(v.CaseWidth), "case_height": n(v.CaseHeight), "cases_per_layer": whole(v.CasesPerLayer),
		"layers": whole(v.Layers), "pallet_length": n(v.PalletLength), "pallet_width": n(v.PalletWidth), "pallet_height": n(v.PalletHeight),
		"pallet_kg": n(v.PalletKg), "max_height": n(v.MaxHeight), "max_kg": n(v.MaxKg), "active": web.Checked(v.Active),
	}), "pack format", "/formats", id))
}

func (s *server) formatUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.formatSave(c, id)
}

func (s *server) formatSave(c *web.Ctx, id int64) error {
	f := c.Form()
	in := domain.Format{
		SKU:           f.Text("sku", "SKU", 30, true),
		Name:          f.Text("name", "Name", 120, true),
		NetGrams:      f.Float("net_grams", "Net content", 0.001, 1e7, true),
		AnnualUnits:   f.Int("annual_units", "Units per year", 0, 1e12, false),
		UnitsPerCase:  f.Int("units_per_case", "Units per case", 1, 100000, true),
		CaseLength:    f.Float("case_length", "Case length", 1, 10000, true),
		CaseWidth:     f.Float("case_width", "Case width", 1, 10000, true),
		CaseHeight:    f.Float("case_height", "Case height", 1, 10000, true),
		CasesPerLayer: f.Int("cases_per_layer", "Cases per layer", 1, 10000, true),
		Layers:        f.Int("layers", "Layers", 1, 200, true),
		PalletLength:  f.Float("pallet_length", "Pallet length", 100, 10000, true),
		PalletWidth:   f.Float("pallet_width", "Pallet width", 100, 10000, true),
		PalletHeight:  f.Float("pallet_height", "Pallet height", 0, 1000, false),
		PalletKg:      f.Float("pallet_kg", "Pallet weight", 0, 500, false),
		MaxHeight:     f.Float("max_height", "Height limit", 0, 10000, false),
		MaxKg:         f.Float("max_kg", "Weight limit", 0, 100000, false),
		Active:        f.Bool("active"),
	}
	return submit(c, f, "Pack format saved.", func() (string, error) {
		newID, err := s.svc.SaveFormat(c.Actor(), id, in)
		return path("/formats/%d", newID), err
	}, func() error {
		d := newForm(f, "pack format", "/formats", id)
		return c.RenderInvalid("format_form", d.Title, d)
	})
}

func (s *server) formatLineSet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	component := f.Text("component", "Component", 30, true)
	qty := f.Float("qty", "Quantity", 0.0001, 100000, true)
	per := f.Choice("per", "Counted per", perOptions, true)
	return act(c, f, path("/formats/%d", id), "Component saved.", func() error {
		return s.svc.SetFormatLine(c.Actor(), id, component, qty, per)
	})
}

func (s *server) formatLineRemove(c *web.Ctx) error {
	return s.removeLine(c, "/formats/%d", "Component removed.", s.svc.RemoveFormatLine)
}

type materialReportPage struct {
	domain.MaterialReport
	Rows   []domain.FormatView
	Pager  web.Pager
	Points []web.Point
}

func (s *server) materialReport(c *web.Ctx) error {
	r, err := s.svc.MaterialReport()
	if err != nil {
		return err
	}
	d := materialReportPage{MaterialReport: r}
	for _, f := range r.Families {
		d.Points = append(d.Points, web.Point{Label: optionLabel(familyOptions, f.Family), Value: f.Kg, Text: fixed(f.Kg, 0) + " kg, " + fixed(f.Percent, 1) + "%"})
	}
	d.Rows, d.Pager = web.Paginate(c, r.Formats, 25)
	return c.Render("material_report", "Packaging material", d)
}

// materialReportExport writes one line per pack format and material family.
func (s *server) materialReportExport(c *web.Ctx) error {
	r, err := s.svc.MaterialReport()
	if err != nil {
		return err
	}
	var out [][]string
	for _, v := range r.Formats {
		for _, f := range v.Families {
			out = append(out, []string{
				v.SKU, v.Name, whole(v.AnnualUnits), f.Family, fixed(f.Grams, 3), fixed(f.Grams*float64(v.AnnualUnits)/1000, 1), yesNo(len(v.Missing) == 0),
			})
		}
	}
	return c.CSV("packaging-material.csv", []string{"sku", "name", "units_per_year", "material", "g_per_unit", "kg_per_year", "complete"}, out)
}
