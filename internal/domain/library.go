package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/packaging-specification-library/internal/platform/audit"
	"zenvosoft.com/packaging-specification-library/internal/platform/fault"
	"zenvosoft.com/packaging-specification-library/internal/platform/store"
)

// Suppliers lists suppliers by code.
func (s *Service) Suppliers(q string, activeOnly bool) ([]Supplier, error) {
	var out []Supplier
	err := s.db.View(func(tx *store.Tx) error {
		out = s.suppliers.List(tx, func(x Supplier) bool {
			return (x.Active || !activeOnly) && has(x.Label()+" "+x.Site+" "+x.Certificate, q)
		})
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// SupplierView is a supplier with everything it makes.
type SupplierView struct {
	Supplier
	Sources []SourceRow
	Checks  []CheckRow
	History []audit.Entry
}

// AcceptedRate is accepted lots / checked lots x 100. Concessions do not count
// as accepted. It is 0 when nothing was checked.
func (v SupplierView) AcceptedRate() float64 {
	if len(v.Checks) == 0 {
		return 0
	}
	n := 0
	for _, c := range v.Checks {
		if c.Result == CheckAccepted {
			n++
		}
	}
	return float64(n) / float64(len(v.Checks)) * 100
}

// SupplierByID returns one supplier with its components and checks.
func (s *Service) SupplierByID(id int64) (SupplierView, error) {
	var v SupplierView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Supplier, err = s.suppliers.Get(tx, id); err != nil {
			return err
		}
		v.Sources = s.sourceRows(tx, func(x Source) bool { return x.SupplierID == id })
		v.Checks = s.checkRows(tx, func(x Check) bool { return x.SupplierID == id })
		v.History = s.audit.For(tx, "supplier", id)
		return nil
	})
	return v, err
}

// SaveSupplier adds a supplier (id 0) or changes one.
func (s *Service) SaveSupplier(actor string, id int64, in Supplier) (int64, error) {
	in.Code = code(in.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.suppliers.First(tx, func(x Supplier) bool { return x.Code == in.Code && x.ID != id }); dup {
			return fault.Invalid("code", "Supplier code %s is already used.", in.Code)
		}
		if id == 0 {
			if err := s.suppliers.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "supplier", id, in.Label())
		}
		x, err := s.suppliers.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Active && !in.Active {
			if n := s.sources.Count(tx, func(r Source) bool { return r.SupplierID == id && r.Status == SourceApproved }); n > 0 {
				return fault.Invalid("active", "This supplier is still approved for %d component(s). Suspend it there first.", n)
			}
		}
		in.Meta = x.Meta
		if err := s.suppliers.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "supplier", id, fmt.Sprintf("%s, in use %t", in.Label(), in.Active))
	})
	return id, err
}

// Materials lists raw materials by code.
func (s *Service) Materials(q string, activeOnly bool) ([]Material, error) {
	var out []Material
	err := s.db.View(func(tx *store.Tx) error {
		out = s.materials.List(tx, func(x Material) bool {
			return (x.Active || !activeOnly) && has(x.Label()+" "+x.Family+" "+x.Mark, q)
		})
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// MaterialUse is a revision that contains a material.
type MaterialUse struct {
	Component Component
	Spec      SpecRow
	Layer     Layer
}

// MaterialView is a material with the revisions that use it.
type MaterialView struct {
	Material
	Uses    []MaterialUse
	History []audit.Entry
}

// MaterialByID returns a material and where it is used now: in revisions that
// are in force, scheduled or being written.
func (s *Service) MaterialByID(id int64) (MaterialView, error) {
	var v MaterialView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Material, err = s.materials.Get(tx, id); err != nil {
			return err
		}
		rows := make(map[int64]SpecRow)
		for _, r := range s.specRows(tx, nil) {
			rows[r.ID] = r
		}
		for _, l := range s.layers.List(tx, func(l Layer) bool { return l.MaterialID == id }) {
			r := rows[l.SpecID]
			if r.State == StateSuperseded || r.State == SpecWithdrawn {
				continue
			}
			v.Uses = append(v.Uses, MaterialUse{Component: r.Component, Spec: r, Layer: l})
		}
		v.History = s.audit.For(tx, "material", id)
		return nil
	})
	return v, err
}

// SaveMaterial adds a material (id 0) or changes one. Layers keep the density
// they were saved with, so released weights never move.
func (s *Service) SaveMaterial(actor string, id int64, in Material) (int64, error) {
	in.Code = code(in.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.materials.First(tx, func(x Material) bool { return x.Code == in.Code && x.ID != id }); dup {
			return fault.Invalid("code", "Material code %s is already used.", in.Code)
		}
		if id == 0 {
			if err := s.materials.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "material", id, in.Label())
		}
		x, err := s.materials.Get(tx, id)
		if err != nil {
			return err
		}
		detail := fmt.Sprintf("%s, in use %t", in.Label(), in.Active)
		if x.Density != in.Density {
			detail += fmt.Sprintf(", density %g to %g", x.Density, in.Density)
		}
		in.Meta = x.Meta
		if err := s.materials.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "material", id, detail)
	})
	return id, err
}

// ComponentRow is a component with the figures a list needs.
type ComponentRow struct {
	Component
	Current SpecRow // ID 0 when no revision is in force
	Open    SpecRow // draft or in review, ID 0 when there is none
	Next    SpecRow // approved but not yet in force
	Ready   int     // suppliers that may deliver to the revision in force
	Sources int
}

// StatusText says whether the component can be bought.
func (r ComponentRow) StatusText() string {
	switch {
	case !r.Active:
		return "Retired"
	case r.Current.ID == 0:
		return "No revision in force"
	case r.Ready == 0:
		return "No supplier ready"
	case r.Ready == 1:
		return "Single source"
	}
	return "Ready"
}

// StatusKind is the badge colour.
func (r ComponentRow) StatusKind() string {
	switch r.StatusText() {
	case "Retired":
		return "muted"
	case "No revision in force", "No supplier ready":
		return "bad"
	case "Single source":
		return "warn"
	}
	return "good"
}

func (s *Service) componentRows(tx *store.Tx, keep func(Component) bool) []ComponentRow {
	specs := make(map[int64][]SpecRow)
	for _, r := range s.specRows(tx, nil) {
		specs[r.ComponentID] = append(specs[r.ComponentID], r)
	}
	sources := make(map[int64][]SourceRow)
	for _, r := range s.sourceRows(tx, nil) {
		sources[r.ComponentID] = append(sources[r.ComponentID], r)
	}
	var out []ComponentRow
	for _, c := range s.components.List(tx, keep) {
		row := ComponentRow{Component: c, Sources: len(sources[c.ID])}
		for _, r := range specs[c.ID] {
			switch r.State {
			case StateCurrent:
				row.Current = r
			case SpecDraft, SpecReview:
				row.Open = r
			case StateScheduled:
				if row.Next.ID == 0 {
					row.Next = r
				}
			}
		}
		for _, r := range sources[c.ID] {
			if r.Ready() {
				row.Ready++
			}
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out
}

// ComponentFilter narrows the component list. Empty fields match everything.
type ComponentFilter struct {
	Q, Level, Kind, State string
}

// Components lists components by code. State is one of nospec, nosupplier,
// single, open or retired; anything else shows the components in use.
func (s *Service) Components(f ComponentFilter) ([]ComponentRow, error) {
	var out []ComponentRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range s.componentRows(tx, func(c Component) bool {
			return c.Active == (f.State != "retired") && has(c.Label()+" "+c.Owner, f.Q) &&
				(f.Level == "" || c.Level == f.Level) && (f.Kind == "" || c.Kind == f.Kind)
		}) {
			t := r.StatusText()
			if f.State == "nospec" && t != "No revision in force" || f.State == "nosupplier" && t != "No supplier ready" ||
				f.State == "single" && t != "Single source" || f.State == "open" && r.Open.ID == 0 {
				continue
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// WhereUsed is a pack format that contains a component.
type WhereUsed struct {
	Format Format
	Line   FormatLine
}

// ComponentView is everything on a component's page.
type ComponentView struct {
	ComponentRow
	Specs   []SpecRow // newest first
	Supply  []SourceRow
	Checks  []CheckRow
	Uses    []WhereUsed
	History []audit.Entry
}

// ComponentByID returns a component with its revisions, suppliers and uses.
func (s *Service) ComponentByID(id int64) (ComponentView, error) {
	var v ComponentView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.components.Get(tx, id); err != nil {
			return err
		}
		v.ComponentRow = s.componentRows(tx, func(c Component) bool { return c.ID == id })[0]
		v.Specs = s.specRows(tx, func(x Spec) bool { return x.ComponentID == id })
		sort.SliceStable(v.Specs, func(a, b int) bool { return v.Specs[a].Number > v.Specs[b].Number })
		v.Supply = s.sourceRows(tx, func(x Source) bool { return x.ComponentID == id })
		v.Checks = s.checkRows(tx, func(x Check) bool { return x.ComponentID == id })
		for _, l := range s.formatLines.List(tx, func(l FormatLine) bool { return l.ComponentID == id }) {
			f, err := s.formats.Get(tx, l.FormatID)
			if err != nil {
				return err
			}
			v.Uses = append(v.Uses, WhereUsed{Format: f, Line: l})
		}
		v.History = s.audit.For(tx, "component", id)
		return nil
	})
	return v, err
}

// ComponentByCode finds a component for the API.
func (s *Service) ComponentByCode(c string) (Component, error) {
	var out Component
	err := s.db.View(func(tx *store.Tx) error {
		var ok bool
		if out, ok = s.components.First(tx, func(x Component) bool { return x.Code == code(c) }); !ok {
			return store.ErrNotFound
		}
		return nil
	})
	return out, err
}

// SaveComponent adds a component (id 0) with an empty first draft, or changes
// one. A component that an active pack format uses cannot be retired.
func (s *Service) SaveComponent(actor string, id int64, in Component) (int64, error) {
	in.Code = code(in.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.components.First(tx, func(x Component) bool { return x.Code == in.Code && x.ID != id }); dup {
			return fault.Invalid("code", "Component code %s is already used.", in.Code)
		}
		if id == 0 {
			in.Active = true
			if err := s.components.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			spec := Spec{ComponentID: id, Number: 1, Status: SpecDraft, Change: "First issue", Author: actor}
			if err := s.specs.Insert(tx, &spec); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "created", "component", id, in.Label()+", draft of Rev 1 opened")
		}
		x, err := s.components.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Active && !in.Active {
			for _, l := range s.formatLines.List(tx, func(l FormatLine) bool { return l.ComponentID == id }) {
				f, err := s.formats.Get(tx, l.FormatID)
				if err != nil {
					return err
				}
				if f.Active {
					return fault.Invalid("active", "Pack format %s still uses this component. Replace it there first.", f.SKU)
				}
			}
		}
		in.Meta = x.Meta
		if err := s.components.Update(tx, &in); err != nil {
			return err
		}
		action := "updated"
		switch {
		case x.Active && !in.Active:
			action = "retired"
		case !x.Active && in.Active:
			action = "brought back"
		}
		return s.audit.Add(tx, actor, action, "component", id, in.Label())
	})
	return id, err
}
