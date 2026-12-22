package domain

import (
	"fmt"
	"math"
	"sort"

	"zenvosoft.com/packaging-specification-library/internal/platform/audit"
	"zenvosoft.com/packaging-specification-library/internal/platform/fault"
	"zenvosoft.com/packaging-specification-library/internal/platform/store"
)

// FormatLineRow is a component of a pack with its weight today.
type FormatLineRow struct {
	FormatLine
	Component ComponentRow
	PerPiece  float64 // g of one component
	PerUnit   float64 // g per consumer unit
}

// FormatView is a pack format with its calculated figures.
type FormatView struct {
	Format
	Lines    []FormatLineRow
	Families []FamilyWeight // g per consumer unit
	Missing  []Component    // components without a revision in force: their weight is not included
	UnitPack float64        // g of packaging per consumer unit, all levels
	CaseKg   float64        // gross
	GrossKg  float64        // loaded pallet, with the pallet itself
	History  []audit.Entry
}

// Ratio is packaging / product x 100.
func (v FormatView) Ratio() float64 {
	if v.NetGrams <= 0 {
		return 0
	}
	return v.UnitPack / v.NetGrams * 100
}

// AnnualKg is packaging per unit x units per year, in kg.
func (v FormatView) AnnualKg() float64 { return v.UnitPack * float64(v.AnnualUnits) / 1000 }

// GridFit is the number of cases per layer that a simple pattern reaches.
func (v FormatView) GridFit() int64 {
	return gridFit(v.PalletLength, v.PalletWidth, v.CaseLength, v.CaseWidth)
}

// Warnings lists what does not add up in the pack.
func (v FormatView) Warnings() []string {
	var out []string
	for _, c := range v.Missing {
		out = append(out, c.Code+" has no revision in force, so its weight is missing below.")
	}
	if fit := v.GridFit(); v.CasesPerLayer > fit {
		out = append(out, fmt.Sprintf("A simple pattern holds %d cases per layer, not %d. Check that an interlocked pattern really fits.", fit, v.CasesPerLayer))
	}
	if v.MaxKg > 0 && v.GrossKg > v.MaxKg {
		out = append(out, fmt.Sprintf("The loaded pallet weighs %.0f kg and the limit is %g kg.", v.GrossKg, v.MaxKg))
	}
	for _, l := range v.Lines {
		if l.Component.Current.ID != 0 && l.Component.Ready == 0 {
			out = append(out, "No supplier is ready to deliver "+l.Component.Label()+".")
		}
	}
	return out
}

// gridFit counts rectangles l x w on a pallet when the layer is made of one
// block, or of two blocks with the cases turned by 90 degrees in the second.
func gridFit(pl, pw, l, w float64) int64 {
	if l <= 0 || w <= 0 {
		return 0
	}
	fit := func(a, b float64) int64 { return int64(math.Floor(a/b + 1e-9)) }
	best := int64(0)
	for _, side := range [][2]float64{{pl, pw}, {pw, pl}} {
		for _, box := range [][2]float64{{l, w}, {w, l}} {
			rows := fit(side[1], box[1])
			for n := int64(0); n <= fit(side[0], box[0]); n++ {
				rest := side[0] - float64(n)*box[0]
				best = max(best, n*rows+fit(rest, box[1])*fit(side[1], box[0]))
			}
		}
	}
	return best
}

func (s *Service) formatViews(tx *store.Tx, keep func(Format) bool) ([]FormatView, error) {
	comps := make(map[int64]ComponentRow)
	for _, r := range s.componentRows(tx, nil) {
		comps[r.ID] = r
	}
	lines := make(map[int64][]FormatLine)
	for _, l := range s.formatLines.List(tx, nil) {
		lines[l.FormatID] = append(lines[l.FormatID], l)
	}
	var out []FormatView
	for _, f := range s.formats.List(tx, keep) {
		v := FormatView{Format: f}
		sums := make(map[string]float64)
		perUnit, perCase, perPallet := 0.0, 0.0, 0.0
		for _, l := range lines[f.ID] {
			r := FormatLineRow{FormatLine: l, Component: comps[l.ComponentID]}
			r.PerPiece = r.Component.Current.Weight
			weight := l.Qty * r.PerPiece
			share := 1.0
			switch l.Per {
			case PerUnit:
				perUnit += weight
			case PerCase:
				perCase += weight
				share = 1 / float64(max(1, f.UnitsPerCase))
			case PerPallet:
				perPallet += weight
				share = 1 / float64(max(1, f.UnitsPerPallet()))
			}
			r.PerUnit = weight * share
			v.UnitPack += r.PerUnit
			if r.Component.Current.ID == 0 {
				v.Missing = append(v.Missing, r.Component.Component)
			} else {
				parts, _, err := s.structure(tx, r.Component.Current.ID)
				if err != nil {
					return nil, err
				}
				for _, p := range parts {
					sums[p.Material.Family] += p.Grams() * l.Qty * share
				}
			}
			v.Lines = append(v.Lines, r)
		}
		v.Families = sortFamilies(sums)
		v.CaseKg = (float64(f.UnitsPerCase)*(f.NetGrams+perUnit) + perCase) / 1000
		v.GrossKg = float64(f.CasesPerPallet())*v.CaseKg + perPallet/1000 + f.PalletKg
		out = append(out, v)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].SKU < out[b].SKU })
	return out, nil
}

// Formats lists pack formats with their figures.
func (s *Service) Formats(q string, retired bool) ([]FormatView, error) {
	var out []FormatView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		out, err = s.formatViews(tx, func(f Format) bool { return f.Active == !retired && has(f.Label(), q) })
		return err
	})
	return out, err
}

// FormatByID returns one pack format.
func (s *Service) FormatByID(id int64) (FormatView, error) {
	var v FormatView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.formats.Get(tx, id); err != nil {
			return err
		}
		list, err := s.formatViews(tx, func(f Format) bool { return f.ID == id })
		if err != nil {
			return err
		}
		v = list[0]
		v.History = s.audit.For(tx, "format", id)
		return nil
	})
	return v, err
}

// SaveFormat adds a pack format (id 0) or changes one. A layer that covers
// more than the pallet and a load above the height limit are refused.
func (s *Service) SaveFormat(actor string, id int64, in Format) (int64, error) {
	in.SKU = code(in.SKU)
	if in.AreaUse() > 100.0001 {
		return id, fault.Invalid("cases_per_layer", "%d cases cover %.0f%% of the pallet. They cannot fit in one layer.", in.CasesPerLayer, in.AreaUse())
	}
	if in.MaxHeight > 0 && in.LoadHeight() > in.MaxHeight {
		return id, fault.Invalid("layers", "The load would be %.0f mm high and the limit is %.0f mm.", in.LoadHeight(), in.MaxHeight)
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.formats.First(tx, func(x Format) bool { return x.SKU == in.SKU && x.ID != id }); dup {
			return fault.Invalid("sku", "Pack format %s already exists.", in.SKU)
		}
		if id == 0 {
			in.Active = true
			if err := s.formats.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "format", id, in.Label())
		}
		x, err := s.formats.Get(tx, id)
		if err != nil {
			return err
		}
		if !x.Active && in.Active {
			for _, l := range s.formatLines.List(tx, func(l FormatLine) bool { return l.FormatID == id }) {
				c, err := s.components.Get(tx, l.ComponentID)
				if err != nil {
					return err
				}
				if !c.Active {
					return fault.Invalid("active", "%s has been retired. Bring it back first.", c.Code)
				}
			}
		}
		in.Meta = x.Meta
		if err := s.formats.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "format", id, fmt.Sprintf("%s, %d per case, %d cases per pallet, in use %t", in.Label(), in.UnitsPerCase, in.CasesPerPallet(), in.Active))
	})
	return id, err
}

func (s *Service) activeFormat(tx *store.Tx, id int64) (Format, error) {
	f, err := s.formats.Get(tx, id)
	if err == nil && !f.Active {
		err = fault.Invalid("", "%s is not in use and cannot be changed.", f.SKU)
	}
	return f, err
}

// SetFormatLine adds a component to a pack or replaces its quantity.
func (s *Service) SetFormatLine(actor string, formatID int64, componentCode string, qty float64, per string) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.activeFormat(tx, formatID); err != nil {
			return err
		}
		c, ok := s.components.First(tx, func(c Component) bool { return c.Code == code(componentCode) })
		if !ok || !c.Active {
			return fault.Invalid("component", "There is no component in use with the code %s.", code(componentCode))
		}
		l, found := s.formatLines.First(tx, func(l FormatLine) bool {
			return l.FormatID == formatID && l.ComponentID == c.ID && l.Per == per
		})
		l.FormatID, l.ComponentID, l.Qty, l.Per = formatID, c.ID, qty, per
		var err error
		if found {
			err = s.formatLines.Update(tx, &l)
		} else {
			err = s.formatLines.Insert(tx, &l)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "component set", "format", formatID, fmt.Sprintf("%g x %s per %s", qty, c.Code, per))
	})
}

// RemoveFormatLine takes a component out of a pack.
func (s *Service) RemoveFormatLine(actor string, formatID, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.activeFormat(tx, formatID); err != nil {
			return err
		}
		l, err := s.formatLines.Get(tx, id)
		if err != nil {
			return err
		}
		if l.FormatID != formatID {
			return store.ErrNotFound
		}
		c, err := s.components.Get(tx, l.ComponentID)
		if err != nil {
			return err
		}
		if err := s.formatLines.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "component removed", "format", formatID, c.Code+" per "+l.Per)
	})
}

// FamilyTotal is one line of the material report.
type FamilyTotal struct {
	Family  string
	Kg      float64
	Percent float64
}

// MaterialReport adds up the packaging material of all active formats.
type MaterialReport struct {
	Formats  []FormatView
	Families []FamilyTotal
	TotalKg  float64
	Missing  int // formats with a component that has no revision in force
}

// MaterialReport works out packaging material per year:
// g per unit x units per year / 1,000, summed over the active pack formats.
func (s *Service) MaterialReport() (MaterialReport, error) {
	var r MaterialReport
	list, err := s.Formats("", false)
	if err != nil {
		return r, err
	}
	sums := make(map[string]float64)
	for _, v := range list {
		r.TotalKg += v.AnnualKg()
		if len(v.Missing) > 0 {
			r.Missing++
		}
		for _, f := range v.Families {
			sums[f.Family] += f.Grams * float64(v.AnnualUnits) / 1000
		}
	}
	for _, f := range sortFamilies(sums) {
		t := FamilyTotal{Family: f.Family, Kg: f.Grams}
		if r.TotalKg > 0 {
			t.Percent = t.Kg / r.TotalKg * 100
		}
		r.Families = append(r.Families, t)
	}
	r.Formats = list
	sort.SliceStable(r.Formats, func(a, b int) bool { return r.Formats[a].AnnualKg() > r.Formats[b].AnnualKg() })
	return r, nil
}

// Dashboard is the summary for the first page.
type Dashboard struct {
	Components int
	NoSpec     []ComponentRow
	NoSupplier []ComponentRow
	Single     int
	Review     []SpecRow // oldest first
	Drafts     int
	Scheduled  []SpecRow
	Confirm    []SourceRow // approved suppliers that have not confirmed
	Tell       []SourceRow // suppliers that do not know the next revision
	Rejected   []CheckRow
	Certs      []Supplier
}

// DashboardData collects the summary.
func (s *Service) DashboardData() (Dashboard, error) {
	var d Dashboard
	err := s.db.View(func(tx *store.Tx) error {
		active := make(map[int64]bool)
		for _, r := range s.componentRows(tx, func(c Component) bool { return c.Active }) {
			active[r.ID] = true
			d.Components++
			switch r.StatusText() {
			case "No revision in force":
				d.NoSpec = append(d.NoSpec, r)
			case "No supplier ready":
				d.NoSupplier = append(d.NoSupplier, r)
			case "Single source":
				d.Single++
			}
		}
		for _, r := range s.specRows(tx, nil) {
			if !active[r.ComponentID] {
				continue
			}
			switch r.State {
			case SpecDraft:
				d.Drafts++
			case SpecReview:
				d.Review = append(d.Review, r)
			case StateScheduled:
				d.Scheduled = append(d.Scheduled, r)
			}
		}
		for _, r := range s.sourceRows(tx, func(x Source) bool { return x.Status == SourceApproved && active[x.ComponentID] }) {
			if r.Current.ID != 0 && !r.Confirmed {
				d.Confirm = append(d.Confirm, r)
			}
			if r.Next.ID != 0 && !r.NextKnown {
				d.Tell = append(d.Tell, r)
			}
		}
		since := Today().AddDate(0, 0, -30)
		d.Rejected = s.checkRows(tx, func(c Check) bool { return c.Result == CheckRejected && c.CreatedAt.After(since) })
		d.Certs = s.suppliers.List(tx, func(x Supplier) bool { return x.Active && (x.CertExpired() || x.CertSoon()) })
		return nil
	})
	sort.SliceStable(d.Review, func(a, b int) bool { return d.Review[a].SubmittedAt.Before(d.Review[b].SubmittedAt) })
	sort.SliceStable(d.Certs, func(a, b int) bool { return d.Certs[a].CertExpires.Before(d.Certs[b].CertExpires) })
	return d, err
}
