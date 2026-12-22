package handlers

import (
	"math"
	"strings"

	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/platform/fault"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
)

type apiComponent struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Level    string  `json:"level"`
	Kind     string  `json:"kind"`
	Revision int64   `json:"revision,omitempty"` // in force; left out when there is none
	WeightG  float64 `json:"weight_g"`
	Ready    int     `json:"suppliers_ready"`
	Status   string  `json:"status"`
}

// apiComponents lists the components in use. Filters: q, level, kind, state.
func (s *server) apiComponents(c *web.Ctx) error {
	rows, err := s.components(c)
	if err != nil {
		return err
	}
	out := make([]apiComponent, 0, len(rows))
	for _, r := range rows {
		out = append(out, apiComponent{
			Code: r.Code, Name: r.Name, Level: r.Level, Kind: r.Kind, Revision: r.Current.Number,
			WeightG: milli(r.Current.Weight), Ready: r.Ready, Status: r.StatusText(),
		})
	}
	return c.JSON(200, map[string]any{"components": out})
}

func milli(v float64) float64 { return math.Round(v*1000) / 1000 }

type apiDimension struct {
	Name     string  `json:"name"`
	Unit     string  `json:"unit"`
	Nominal  float64 `json:"nominal"`
	Low      float64 `json:"low"`
	High     float64 `json:"high"`
	Method   string  `json:"method"`
	Critical bool    `json:"critical"`
}

type apiLayer struct {
	Position int64   `json:"position"`
	Material string  `json:"material"`
	Name     string  `json:"name"`
	Family   string  `json:"family"`
	Purpose  string  `json:"purpose"`
	Amount   string  `json:"amount"`
	WeightG  float64 `json:"weight_g"`
}

type apiSupplier struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	ItemNumber string `json:"item_number"`
	Ready      bool   `json:"ready"`
	Status     string `json:"status"`
}

// apiSpec returns the revision of a component that is in force today.
func (s *server) apiSpec(c *web.Ctx) error {
	comp, err := s.svc.ComponentByCode(c.R.PathValue("code"))
	if err != nil {
		return err
	}
	v, err := s.svc.CurrentSpec(comp.ID)
	if err != nil {
		return err
	}
	dims := make([]apiDimension, 0, len(v.Dimensions))
	for _, d := range v.Dimensions {
		dims = append(dims, apiDimension{Name: d.Name, Unit: d.Unit, Nominal: d.Nominal, Low: d.Low(), High: d.High(), Method: d.Method, Critical: d.Critical})
	}
	layers := make([]apiLayer, 0, len(v.Structure))
	for _, l := range v.Structure {
		layers = append(layers, apiLayer{
			Position: l.Position, Material: l.Material.Code, Name: l.Material.Name, Family: l.Material.Family,
			Purpose: l.Purpose, Amount: l.Amount(), WeightG: milli(l.Grams()),
		})
	}
	suppliers := make([]apiSupplier, 0, len(v.Supply))
	for _, r := range v.Supply {
		suppliers = append(suppliers, apiSupplier{Code: r.Supplier.Code, Name: r.Supplier.Name, ItemNumber: r.ItemNumber, Ready: r.Ready(), Status: r.StatusText()})
	}
	return c.JSON(200, map[string]any{
		"component": comp.Code, "name": comp.Name, "revision": v.Number, "in_force_from": web.FormatDate(v.EffectiveFrom),
		"drawing": v.Drawing, "weight_g": milli(v.Weight), "recycled_percent": milli(v.Recycled),
		"dimensions": dims, "materials": layers, "suppliers": suppliers,
	})
}

// apiFormats lists the active pack formats with their packaging weight.
func (s *server) apiFormats(c *web.Ctx) error {
	rows, err := s.svc.Formats(c.Query("q"), false)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, v := range rows {
		families := make(map[string]float64, len(v.Families))
		for _, f := range v.Families {
			families[f.Family] = milli(f.Grams)
		}
		out = append(out, map[string]any{
			"sku": v.SKU, "name": v.Name, "units_per_case": v.UnitsPerCase, "cases_per_pallet": v.CasesPerPallet(),
			"packaging_g_per_unit": milli(v.UnitPack), "by_material_g": families, "case_kg": milli(v.CaseKg), "pallet_kg": milli(v.GrossKg),
			"complete": len(v.Missing) == 0,
		})
	}
	return c.JSON(200, map[string]any{"formats": out})
}

// apiCheckCreate records a lot check, for example from a measuring device. It
// answers 201 for a new check and 200 when the ref is already known.
func (s *server) apiCheckCreate(c *web.Ctx) error {
	var in struct {
		Component string               `json:"component"`
		Supplier  string               `json:"supplier"`
		Lot       string               `json:"lot"`
		Note      string               `json:"note"`
		Ref       string               `json:"ref"`
		Readings  map[string][]float64 `json:"readings"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len(in.Lot) > 40 || len(in.Note) > 300 || len(in.Ref) > 100 {
		return fault.Invalid("", "The lot, note or ref is too long.")
	}
	comp, err := s.svc.ComponentByCode(in.Component)
	if err != nil {
		return err
	}
	list, err := s.svc.Suppliers("", false)
	if err != nil {
		return err
	}
	input := domain.CheckInput{ComponentID: comp.ID, Lot: in.Lot, Note: in.Note, Ref: strings.TrimSpace(in.Ref), Values: make(map[string][]float64)}
	for _, x := range list {
		if strings.EqualFold(x.Code, strings.TrimSpace(in.Supplier)) {
			input.SupplierID = x.ID
		}
	}
	for name, values := range in.Readings {
		input.Values[strings.ToLower(strings.TrimSpace(name))] = values
	}
	id, repeated, err := s.svc.RecordCheck(c.Actor(), input)
	if err != nil {
		return err
	}
	v, err := s.svc.CheckByID(id)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(v.Readings))
	for _, r := range v.Readings {
		out = append(out, map[string]any{"name": r.Name, "low": r.Low(), "high": r.High(), "mean": milli(r.Mean()), "out": r.Out()})
	}
	status := 201
	if repeated {
		status = 200
	}
	return c.JSON(status, map[string]any{
		"id": id, "result": v.Result, "critical_out": v.CriticalFail, "revision": v.Spec.Number, "lot": v.Lot, "readings": out,
	})
}
