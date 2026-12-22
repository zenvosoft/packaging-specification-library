package domain

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/packaging-specification-library/internal/platform/audit"
	"zenvosoft.com/packaging-specification-library/internal/platform/fault"
	"zenvosoft.com/packaging-specification-library/internal/platform/store"
)

const maxReadings = 50 // values per dimension in one check

// SourceRow is a supplier of a component with its standing today.
type SourceRow struct {
	Source
	Supplier  Supplier
	Component Component
	Current   Spec // revision in force, ID 0 without one
	Next      Spec // approved revision that starts later, ID 0 without one
	Confirmed bool // the supplier confirmed the revision in force
	NextKnown bool // the supplier confirmed the next revision
	Passed    bool // a lot was accepted against the revision in force
}

// Ready reports whether orders may be placed: approved, and the revision in
// force is confirmed.
func (r SourceRow) Ready() bool {
	return r.Status == SourceApproved && r.Current.ID != 0 && r.Confirmed
}

// StatusText is the standing in words.
func (r SourceRow) StatusText() string {
	switch {
	case r.Status != SourceApproved:
		return word(r.Status)
	case r.Ready():
		return "Ready to order"
	case r.Current.ID == 0:
		return "Approved, no revision in force"
	}
	return "Must confirm " + r.Current.Rev()
}

// StatusKind is the badge colour.
func (r SourceRow) StatusKind() string {
	switch {
	case r.Status != SourceApproved:
		return colour(r.Status)
	case r.Ready():
		return "good"
	}
	return "warn"
}

func (s *Service) sourceRows(tx *store.Tx, keep func(Source) bool) []SourceRow {
	specs := make(map[int64][]Spec)
	for _, x := range s.specs.List(tx, func(x Spec) bool { return x.Status == SpecApproved }) {
		specs[x.ComponentID] = append(specs[x.ComponentID], x)
	}
	type pair struct{ source, spec int64 }
	acked := make(map[pair]bool)
	for _, a := range s.acks.List(tx, nil) {
		acked[pair{a.SourceID, a.SpecID}] = true
	}
	passed := make(map[pair]bool) // by supplier and revision
	for _, c := range s.checks.List(tx, func(c Check) bool { return c.Result != CheckRejected }) {
		passed[pair{c.SupplierID, c.SpecID}] = true
	}
	var out []SourceRow
	for _, x := range s.sources.List(tx, keep) {
		r := SourceRow{Source: x}
		r.Supplier, _ = s.suppliers.Get(tx, x.SupplierID)
		r.Component, _ = s.components.Get(tx, x.ComponentID)
		now := inForce(specs[x.ComponentID], Today())
		for _, y := range specs[x.ComponentID] {
			if y.ID == now {
				r.Current = y
			}
		}
		for _, y := range specs[x.ComponentID] {
			if y.Number > r.Current.Number && (r.Next.ID == 0 || y.Number < r.Next.Number) {
				r.Next = y
			}
		}
		r.Confirmed = now != 0 && acked[pair{x.ID, now}]
		r.NextKnown = r.Next.ID != 0 && acked[pair{x.ID, r.Next.ID}]
		r.Passed = now != 0 && passed[pair{x.SupplierID, now}]
		out = append(out, r)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Component.Code != out[b].Component.Code {
			return out[a].Component.Code < out[b].Component.Code
		}
		return out[a].Supplier.Code < out[b].Supplier.Code
	})
	return out
}

// Sources lists every supplier of every component in use. State is ready,
// confirm, trial or suspended; anything else shows all.
func (s *Service) Sources(q, state string) ([]SourceRow, error) {
	var out []SourceRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range s.sourceRows(tx, nil) {
			if !r.Component.Active || !has(r.Component.Label()+" "+r.Supplier.Label()+" "+r.ItemNumber, q) {
				continue
			}
			if state == "ready" && !r.Ready() || state == "confirm" && (r.Status != SourceApproved || r.Ready()) ||
				state == SourceTrial && r.Status != SourceTrial || state == SourceSuspended && r.Status != SourceSuspended {
				continue
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// SourceView is everything on the page of one supplier of a component.
type SourceView struct {
	SourceRow
	Acks    []AckRow
	Checks  []CheckRow
	History []audit.Entry
}

// AckRow is a confirmation with its revision.
type AckRow struct {
	Ack
	Spec Spec
}

// SourceByID returns one supplier of a component.
func (s *Service) SourceByID(id int64) (SourceView, error) {
	var v SourceView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.sources.Get(tx, id); err != nil {
			return err
		}
		v.SourceRow = s.sourceRows(tx, func(x Source) bool { return x.ID == id })[0]
		for _, a := range s.acks.List(tx, func(a Ack) bool { return a.SourceID == id }) {
			spec, err := s.specs.Get(tx, a.SpecID)
			if err != nil {
				return err
			}
			v.Acks = append(v.Acks, AckRow{Ack: a, Spec: spec})
		}
		v.Checks = s.checkRows(tx, func(c Check) bool { return c.ComponentID == v.ComponentID && c.SupplierID == v.SupplierID })
		v.History = s.audit.For(tx, "source", id)
		return nil
	})
	return v, err
}

// SaveSource adds a supplier to a component on trial (id 0), or changes its
// commercial data.
func (s *Service) SaveSource(actor string, id int64, in Source) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if id == 0 {
			c, err := s.components.Get(tx, in.ComponentID)
			if err != nil {
				return err
			}
			if !c.Active {
				return fault.Invalid("", "%s is retired.", c.Code)
			}
			sup, err := s.suppliers.Get(tx, in.SupplierID)
			if err != nil {
				return err
			}
			if !sup.Active {
				return fault.Invalid("supplier_id", "%s is not in use.", sup.Name)
			}
			if _, dup := s.sources.First(tx, func(x Source) bool { return x.ComponentID == c.ID && x.SupplierID == sup.ID }); dup {
				return fault.Invalid("supplier_id", "%s is already listed for %s.", sup.Name, c.Code)
			}
			in.Status = SourceTrial
			if err := s.sources.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			if err := s.audit.Add(tx, actor, "supplier added", "component", c.ID, sup.Label()+" on trial"); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "created", "source", id, sup.Label()+" for "+c.Label())
		}
		x, err := s.sources.Get(tx, id)
		if err != nil {
			return err
		}
		detail := fmt.Sprintf("price %g to %g, lead time %d to %d days", x.Price, in.Price, x.LeadDays, in.LeadDays)
		x.ItemNumber, x.LeadDays, x.MinOrder, x.Price = in.ItemNumber, in.LeadDays, in.MinOrder, in.Price
		if err := s.sources.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "source", id, detail)
	})
	return id, err
}

// Confirm records that the supplier works to a revision, which must be in
// force or the next to come.
func (s *Service) Confirm(actor string, id, specID int64, person string, date time.Time) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.sources.Get(tx, id); err != nil {
			return err
		}
		r := s.sourceRows(tx, func(x Source) bool { return x.ID == id })[0]
		if specID == 0 || (specID != r.Current.ID && specID != r.Next.ID) {
			return fault.Invalid("spec_id", "Only the revision in force or the next one can be confirmed.")
		}
		if s.acks.Count(tx, func(a Ack) bool { return a.SourceID == id && a.SpecID == specID }) > 0 {
			return fault.Invalid("spec_id", "%s has already confirmed this revision.", r.Supplier.Name)
		}
		spec, err := s.specs.Get(tx, specID)
		if err != nil {
			return err
		}
		if date.After(Today()) {
			return fault.Invalid("date", "The confirmation date is in the future.")
		}
		if approved := spec.ApprovedAt.Local(); date.Before(time.Date(approved.Year(), approved.Month(), approved.Day(), 0, 0, 0, 0, time.Local)) {
			return fault.Invalid("date", "%s was approved on %s and cannot have been confirmed before.", spec.Rev(), day(approved))
		}
		a := Ack{SourceID: id, SpecID: specID, Person: person, Date: date, By: actor}
		if err := s.acks.Insert(tx, &a); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "confirmed", "source", id, spec.Rev()+" by "+person+" on "+day(date))
	})
}

// ApproveSource lets a trial supplier deliver. It needs the supplier's
// confirmation of the revision in force and an accepted check against it.
func (s *Service) ApproveSource(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.sources.Get(tx, id)
		if err != nil {
			return err
		}
		r := s.sourceRows(tx, func(y Source) bool { return y.ID == id })[0]
		switch {
		case x.Status != SourceTrial:
			return fault.Invalid("", "Only a supplier on trial can be approved.")
		case !r.Supplier.Active:
			return fault.Invalid("", "%s is not in use.", r.Supplier.Name)
		case r.Current.ID == 0:
			return fault.Invalid("", "%s has no revision in force.", r.Component.Code)
		case !r.Confirmed:
			return fault.Invalid("", "%s has not confirmed %s yet.", r.Supplier.Name, r.Current.Rev())
		case !r.Passed:
			return fault.Invalid("", "No lot from %s has been accepted against %s yet.", r.Supplier.Name, r.Current.Rev())
		case r.Supplier.CertExpired():
			return fault.Invalid("", "The certificate of %s expired on %s.", r.Supplier.Name, day(r.Supplier.CertExpires))
		}
		x.Status, x.Reason = SourceApproved, ""
		if err := s.sources.Update(tx, &x); err != nil {
			return err
		}
		if err := s.audit.Add(tx, actor, "supplier approved", "component", x.ComponentID, r.Supplier.Label()); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "approved", "source", id, "against "+r.Current.Rev())
	})
}

// SuspendSource stops orders to a supplier.
func (s *Service) SuspendSource(actor string, id int64, reason string) error {
	return s.moveSource(actor, id, SourceSuspended, "suspended", reason, SourceTrial, SourceApproved)
}

// ReopenSource puts a suspended supplier back on trial.
func (s *Service) ReopenSource(actor string, id int64, reason string) error {
	return s.moveSource(actor, id, SourceTrial, "put back on trial", reason, SourceSuspended)
}

func (s *Service) moveSource(actor string, id int64, to, action, reason string, from ...string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.sources.Get(tx, id)
		if err != nil {
			return err
		}
		if !strings.Contains(strings.Join(from, " "), x.Status) {
			return fault.Invalid("", "This is not possible while the supplier is %s.", strings.ToLower(word(x.Status)))
		}
		x.Status, x.Reason = to, reason
		if err := s.sources.Update(tx, &x); err != nil {
			return err
		}
		sup, err := s.suppliers.Get(tx, x.SupplierID)
		if err != nil {
			return err
		}
		if err := s.audit.Add(tx, actor, "supplier "+action, "component", x.ComponentID, sup.Label()+": "+reason); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "source", id, reason)
	})
}

// CheckRow is a check with its names.
type CheckRow struct {
	Check
	Component Component
	Supplier  Supplier
	Spec      Spec
}

func (s *Service) checkRows(tx *store.Tx, keep func(Check) bool) []CheckRow {
	list := s.checks.List(tx, keep)
	out := make([]CheckRow, 0, len(list))
	for n := len(list) - 1; n >= 0; n-- {
		r := CheckRow{Check: list[n]}
		r.Component, _ = s.components.Get(tx, r.ComponentID)
		r.Supplier, _ = s.suppliers.Get(tx, r.SupplierID)
		r.Spec, _ = s.specs.Get(tx, r.SpecID)
		out = append(out, r)
	}
	return out
}

// Checks lists lot checks, newest first.
func (s *Service) Checks(q, result string, from, to time.Time) ([]CheckRow, error) {
	var out []CheckRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range s.checkRows(tx, func(c Check) bool {
			return (result == "" || c.Result == result) && !c.CreatedAt.Before(from) && (to.IsZero() || c.CreatedAt.Before(to))
		}) {
			if has(r.Component.Label()+" "+r.Supplier.Label()+" "+r.Lot, q) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

// ReadingRow is a measured dimension with its statistics.
type ReadingRow struct {
	Dimension
	Values []float64
}

// Out counts the values outside the limits.
func (r ReadingRow) Out() int {
	n := 0
	for _, v := range r.Values {
		if !r.Within(v) {
			n++
		}
	}
	return n
}

// Mean is the average of the values.
func (r ReadingRow) Mean() float64 {
	if len(r.Values) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range r.Values {
		sum += v
	}
	return sum / float64(len(r.Values))
}

// Min is the smallest value.
func (r ReadingRow) Min() float64 {
	if len(r.Values) == 0 {
		return 0
	}
	low := r.Values[0]
	for _, v := range r.Values {
		low = math.Min(low, v)
	}
	return low
}

// Max is the largest value.
func (r ReadingRow) Max() float64 {
	if len(r.Values) == 0 {
		return 0
	}
	high := r.Values[0]
	for _, v := range r.Values {
		high = math.Max(high, v)
	}
	return high
}

// CheckView is everything on a check's page.
type CheckView struct {
	CheckRow
	Readings []ReadingRow
	Skipped  []Dimension // not critical and not measured
	History  []audit.Entry
}

// CheckByID returns a check with its readings.
func (s *Service) CheckByID(id int64) (CheckView, error) {
	var v CheckView
	err := s.db.View(func(tx *store.Tx) error {
		c, err := s.checks.Get(tx, id)
		if err != nil {
			return err
		}
		v.CheckRow = s.checkRows(tx, func(x Check) bool { return x.ID == id })[0]
		values := make(map[int64][]float64)
		for _, r := range s.readings.List(tx, func(r Reading) bool { return r.CheckID == id }) {
			values[r.DimensionID] = r.Values
		}
		for _, d := range s.dimensions.List(tx, func(d Dimension) bool { return d.SpecID == c.SpecID }) {
			if list := values[d.ID]; len(list) > 0 {
				v.Readings = append(v.Readings, ReadingRow{Dimension: d, Values: list})
			} else {
				v.Skipped = append(v.Skipped, d)
			}
		}
		v.History = s.audit.For(tx, "check", id)
		return nil
	})
	return v, err
}

// CheckInput is one lot check. Values are keyed by the dimension name in lower
// case.
type CheckInput struct {
	ComponentID, SupplierID int64
	Lot, Note, Ref          string
	Values                  map[string][]float64
}

// RecordCheck compares the readings of a lot with the revision in force. Every
// critical dimension must be measured. A lot is accepted when all readings are
// within the limits. It returns the existing check when ref is already known.
func (s *Service) RecordCheck(actor string, in CheckInput) (id int64, repeated bool, err error) {
	in.Lot = code(in.Lot)
	err = s.db.Update(func(tx *store.Tx) error {
		if in.Ref != "" {
			if c, found := s.checks.First(tx, func(c Check) bool { return c.Ref == in.Ref }); found {
				id, repeated = c.ID, true
				return nil
			}
		}
		comp, err := s.components.Get(tx, in.ComponentID)
		if err != nil {
			return err
		}
		spec, ok := s.currentSpec(tx, comp.ID)
		if !ok {
			return fault.Invalid("", "%s has no revision in force to check against.", comp.Code)
		}
		src, ok := s.sources.First(tx, func(x Source) bool { return x.ComponentID == comp.ID && x.SupplierID == in.SupplierID })
		if !ok {
			return fault.Invalid("supplier_id", "This supplier is not listed for %s.", comp.Code)
		}
		if src.Status == SourceSuspended {
			return fault.Invalid("supplier_id", "This supplier is suspended for %s: %s", comp.Code, src.Reason)
		}
		if in.Lot == "" {
			return fault.Invalid("lot", "Lot is required.")
		}
		if _, dup := s.checks.First(tx, func(c Check) bool {
			return c.ComponentID == comp.ID && c.SupplierID == in.SupplierID && c.Lot == in.Lot && c.Result != CheckRejected
		}); dup {
			return fault.Invalid("lot", "Lot %s of this supplier has already been accepted.", in.Lot)
		}
		c := Check{
			ComponentID: comp.ID, SpecID: spec.ID, SupplierID: in.SupplierID, Lot: in.Lot,
			Result: CheckAccepted, Note: in.Note, Ref: in.Ref, By: actor,
		}
		known := make(map[string]bool)
		var rows []ReadingRow
		for _, d := range s.dimensions.List(tx, func(d Dimension) bool { return d.SpecID == spec.ID }) {
			key := strings.ToLower(d.Name)
			known[key] = true
			list := in.Values[key]
			if len(list) == 0 {
				if d.Critical {
					return fault.Invalid(fmt.Sprintf("dim_%d", d.ID), "%s is critical and must be measured.", d.Name)
				}
				continue
			}
			if len(list) > maxReadings {
				return fault.Invalid(fmt.Sprintf("dim_%d", d.ID), "%s: at most %d values.", d.Name, maxReadings)
			}
			r := ReadingRow{Dimension: d, Values: list}
			if r.Out() > 0 {
				c.Result = CheckRejected
				c.CriticalFail = c.CriticalFail || d.Critical
			}
			rows = append(rows, r)
		}
		for name := range in.Values {
			if !known[name] {
				return fault.Invalid("", "%s has no dimension called %q.", spec.Rev(), name)
			}
		}
		if len(rows) == 0 {
			return fault.Invalid("", "Enter at least one measured value.")
		}
		if err := s.checks.Insert(tx, &c); err != nil {
			return err
		}
		for _, r := range rows {
			x := Reading{CheckID: c.ID, DimensionID: r.Dimension.ID, Values: r.Values}
			if err := s.readings.Insert(tx, &x); err != nil {
				return err
			}
		}
		id = c.ID
		return s.audit.Add(tx, actor, "checked", "check", id, fmt.Sprintf("%s lot %s against %s: %s", comp.Code, in.Lot, spec.Rev(), strings.ToLower(word(c.Result))))
	})
	return id, repeated, err
}

// Concede accepts a rejected lot although it is out of tolerance. That is not
// possible for critical dimensions, nor for the person who measured.
func (s *Service) Concede(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.checks.Get(tx, id)
		if err != nil {
			return err
		}
		switch {
		case c.Result != CheckRejected:
			return fault.Invalid("", "Only a rejected lot can be accepted by concession.")
		case c.CriticalFail:
			return fault.Invalid("", "A critical dimension is out of tolerance. This lot cannot be accepted by concession.")
		case c.By == actor:
			return fault.Invalid("", "You measured this lot, so someone else has to decide on it.")
		}
		if _, dup := s.checks.First(tx, func(x Check) bool {
			return x.ComponentID == c.ComponentID && x.SupplierID == c.SupplierID && x.Lot == c.Lot && x.Result != CheckRejected
		}); dup {
			return fault.Invalid("", "A later check of this lot has already been accepted.")
		}
		c.Result, c.DecidedBy, c.DecisionNote = CheckConcession, actor, reason
		if err := s.checks.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "accepted by concession", "check", id, reason)
	})
}
