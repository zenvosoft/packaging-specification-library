package domain

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/packaging-specification-library/internal/platform/audit"
	"zenvosoft.com/packaging-specification-library/internal/platform/fault"
	"zenvosoft.com/packaging-specification-library/internal/platform/store"
)

const (
	maxValue  = 1e9
	maxImport = 200 // dimensions in one file
)

// SpecRow is a revision with its component, its state today and its weight.
type SpecRow struct {
	Spec
	Component Component
	State     string
	Weight    float64 // g per piece, sum of the layers
}

// StateText is the state in words.
func (r SpecRow) StateText() string { return word(r.State) }

// StateKind is the badge colour.
func (r SpecRow) StateKind() string { return colour(r.State) }

// inForce picks the revision that applies on a day: the approved revision with
// the highest number whose effective date has been reached.
func inForce(list []Spec, on time.Time) int64 {
	var best Spec
	for _, x := range list {
		if x.Status == SpecApproved && !x.EffectiveFrom.After(on) && x.Number > best.Number {
			best = x
		}
	}
	return best.ID
}

// currentSpec returns the revision in force today; ok is false without one.
func (s *Service) currentSpec(tx *store.Tx, componentID int64) (Spec, bool) {
	list := s.specs.List(tx, func(x Spec) bool { return x.ComponentID == componentID })
	id := inForce(list, Today())
	for _, x := range list {
		if x.ID == id {
			return x, true
		}
	}
	return Spec{}, false
}

func (s *Service) specRows(tx *store.Tx, keep func(Spec) bool) []SpecRow {
	all := make(map[int64][]Spec)
	for _, x := range s.specs.List(tx, nil) {
		all[x.ComponentID] = append(all[x.ComponentID], x)
	}
	weights := make(map[int64]float64)
	for _, l := range s.layers.List(tx, nil) {
		weights[l.SpecID] += l.Grams()
	}
	current := make(map[int64]Spec)
	for id, list := range all {
		now := inForce(list, Today())
		for _, x := range list {
			if x.ID == now {
				current[id] = x
			}
		}
	}
	var out []SpecRow
	for _, x := range s.specs.List(tx, keep) {
		r := SpecRow{Spec: x, State: x.Status, Weight: weights[x.ID]}
		if x.Status == SpecApproved {
			switch now := current[x.ComponentID]; {
			case x.ID == now.ID:
				r.State = StateCurrent
			case x.Number < now.Number:
				r.State = StateSuperseded
			default:
				r.State = StateScheduled
			}
		}
		r.Component, _ = s.components.Get(tx, x.ComponentID)
		out = append(out, r)
	}
	return out
}

// LayerRow is a layer with its material.
type LayerRow struct {
	Layer
	Material Material
	Share    float64 // percent of the weight of the piece
}

// SpecView is everything on a revision's page.
type SpecView struct {
	SpecRow
	Dimensions []Dimension
	Structure  []LayerRow
	Families   []FamilyWeight
	Recycled   float64 // percent by weight
	Others     []SpecRow
	Supply     []SourceRow
	History    []audit.Entry
}

// FamilyWeight is the weight of one material family.
type FamilyWeight struct {
	Family string
	Grams  float64
}

func (s *Service) structure(tx *store.Tx, specID int64) ([]LayerRow, float64, error) {
	var out []LayerRow
	total := 0.0
	for _, l := range s.layers.List(tx, func(l Layer) bool { return l.SpecID == specID }) {
		m, err := s.materials.Get(tx, l.MaterialID)
		if err != nil {
			return nil, 0, err
		}
		total += l.Grams()
		out = append(out, LayerRow{Layer: l, Material: m})
	}
	for i := range out {
		if total > 0 {
			out[i].Share = out[i].Grams() / total * 100
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Position < out[b].Position })
	return out, total, nil
}

func familySums(rows []LayerRow) []FamilyWeight {
	sums := make(map[string]float64)
	for _, r := range rows {
		sums[r.Material.Family] += r.Grams()
	}
	return sortFamilies(sums)
}

func sortFamilies(sums map[string]float64) []FamilyWeight {
	out := make([]FamilyWeight, 0, len(sums))
	for k, v := range sums {
		out = append(out, FamilyWeight{Family: k, Grams: v})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Grams != out[b].Grams {
			return out[a].Grams > out[b].Grams
		}
		return out[a].Family < out[b].Family
	})
	return out
}

// SpecByID returns a revision with its dimensions and structure.
func (s *Service) SpecByID(id int64) (SpecView, error) {
	var v SpecView
	err := s.db.View(func(tx *store.Tx) error {
		x, err := s.specs.Get(tx, id)
		if err != nil {
			return err
		}
		v.SpecRow = s.specRows(tx, func(y Spec) bool { return y.ID == id })[0]
		v.Dimensions = s.dimensions.List(tx, func(d Dimension) bool { return d.SpecID == id })
		if v.Structure, _, err = s.structure(tx, id); err != nil {
			return err
		}
		v.Families = familySums(v.Structure)
		for _, l := range v.Structure {
			v.Recycled += l.Share * l.Material.Recycled / 100
		}
		v.Others = s.specRows(tx, func(y Spec) bool { return y.ComponentID == x.ComponentID && y.ID != id })
		sort.SliceStable(v.Others, func(a, b int) bool { return v.Others[a].Number > v.Others[b].Number })
		v.Supply = s.sourceRows(tx, func(r Source) bool { return r.ComponentID == x.ComponentID })
		v.History = s.audit.For(tx, "spec", id)
		return nil
	})
	return v, err
}

// CurrentSpec returns the revision of a component that is in force today.
func (s *Service) CurrentSpec(componentID int64) (SpecView, error) {
	var id int64
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.currentSpec(tx, componentID)
		if !ok {
			return store.ErrNotFound
		}
		id = x.ID
		return nil
	})
	if err != nil {
		return SpecView{}, err
	}
	return s.SpecByID(id)
}

// Revise opens a new draft as a copy of the newest approved revision. A
// component has at most one revision in work.
func (s *Service) Revise(actor string, componentID int64, change string) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.components.Get(tx, componentID)
		if err != nil {
			return err
		}
		if !c.Active {
			return fault.Invalid("", "%s is retired. Bring it back before you revise it.", c.Code)
		}
		var base Spec
		number := int64(0)
		for _, x := range s.specs.List(tx, func(x Spec) bool { return x.ComponentID == componentID }) {
			if x.Status == SpecDraft || x.Status == SpecReview {
				return fault.Invalid("", "%s is already in work. Finish or withdraw it first.", x.Rev())
			}
			if x.Status == SpecApproved && x.Number > base.Number {
				base = x
			}
			number = max(number, x.Number)
		}
		in := Spec{
			ComponentID: componentID, Number: number + 1, Status: SpecDraft, Change: change, Author: actor,
			Drawing: base.Drawing, Storage: base.Storage, ShelfMonths: base.ShelfMonths, Notes: base.Notes,
		}
		if err := s.specs.Insert(tx, &in); err != nil {
			return err
		}
		id = in.ID
		if base.ID != 0 {
			for _, d := range s.dimensions.List(tx, func(d Dimension) bool { return d.SpecID == base.ID }) {
				d.SpecID = id
				if err := s.dimensions.Insert(tx, &d); err != nil {
					return err
				}
			}
			for _, l := range s.layers.List(tx, func(l Layer) bool { return l.SpecID == base.ID }) {
				l.SpecID = id
				if err := s.layers.Insert(tx, &l); err != nil {
					return err
				}
			}
		}
		if err := s.audit.Add(tx, actor, "revision opened", "component", componentID, in.Rev()+": "+change); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "created", "spec", id, c.Code+" "+in.Rev())
	})
	return id, err
}

func (s *Service) draft(tx *store.Tx, id int64) (Spec, error) {
	x, err := s.specs.Get(tx, id)
	if err == nil && !x.Editable() {
		err = fault.Invalid("", "%s is not a draft and cannot be changed. Open a new revision instead.", x.Rev())
	}
	return x, err
}

// UpdateSpec changes the general part of a draft.
func (s *Service) UpdateSpec(actor string, id int64, in Spec) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		x.Change, x.Drawing, x.Storage, x.ShelfMonths, x.Notes = in.Change, in.Drawing, in.Storage, in.ShelfMonths, in.Notes
		if err := s.specs.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "spec", id, "general part")
	})
}

func validDimension(d Dimension) error {
	switch {
	case strings.TrimSpace(d.Name) == "":
		return fault.Invalid("name", "Every dimension needs a name.")
	case len([]rune(d.Name)) > 60 || len([]rune(d.Unit)) > 12 || len([]rune(d.Method)) > 80:
		return fault.Invalid("name", "%s: the name, unit or method is too long.", d.Name)
	case math.Abs(d.Nominal) > maxValue || d.Minus > maxValue || d.Plus > maxValue:
		return fault.Invalid("nominal", "%s: the value is too large.", d.Name)
	case d.Minus < 0 || d.Plus < 0:
		return fault.Invalid("minus", "%s: give tolerances without a sign.", d.Name)
	case d.Minus == 0 && d.Plus == 0:
		return fault.Invalid("plus", "%s: give at least one tolerance. Nothing can be made to exactly %g.", d.Name, d.Nominal)
	}
	return nil
}

// putDimension adds a dimension or replaces the one with the same name.
func (s *Service) putDimension(tx *store.Tx, specID int64, d Dimension) error {
	if err := validDimension(d); err != nil {
		return err
	}
	old, found := s.dimensions.First(tx, func(x Dimension) bool { return x.SpecID == specID && strings.EqualFold(x.Name, d.Name) })
	d.SpecID = specID
	if !found {
		return s.dimensions.Insert(tx, &d)
	}
	d.Meta = old.Meta
	return s.dimensions.Update(tx, &d)
}

// SetDimension writes one dimension of a draft.
func (s *Service) SetDimension(actor string, specID int64, d Dimension) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draft(tx, specID); err != nil {
			return err
		}
		if err := s.putDimension(tx, specID, d); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "dimension set", "spec", specID, d.Name+" "+d.Text())
	})
}

// RemoveDimension takes a dimension off a draft.
func (s *Service) RemoveDimension(actor string, specID, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draft(tx, specID); err != nil {
			return err
		}
		d, err := s.dimensions.Get(tx, id)
		if err != nil {
			return err
		}
		if d.SpecID != specID {
			return store.ErrNotFound
		}
		if err := s.dimensions.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "dimension removed", "spec", specID, d.Name)
	})
}

// ParseDimensions reads a CSV table with the columns name, unit, nominal,
// minus, plus, method, critical. A comma or semicolon separates the columns.
// With semicolons, a decimal comma is understood.
func ParseDimensions(raw string) ([]Dimension, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if raw == "" {
		return nil, fault.Invalid("file", "Choose a file or paste the table.")
	}
	first, _, _ := strings.Cut(raw, "\n")
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	semicolon := strings.Contains(first, ";")
	if semicolon {
		r.Comma = ';'
	}
	var out []Dimension
	seen := make(map[string]bool)
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fault.Invalid("file", "The table could not be read: %v.", err)
		}
		line, _ := r.FieldPos(0)
		if len(out) == 0 && strings.EqualFold(strings.TrimSpace(rec[0]), "name") {
			continue
		}
		if len(rec) < 5 {
			return nil, fault.Invalid("file", "Line %d has %d columns. Name, unit, nominal, minus and plus are needed.", line, len(rec))
		}
		cell := func(i int) string {
			if i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		d := Dimension{Name: cell(0), Unit: cell(1), Method: cell(5)}
		for i, dst := range []*float64{&d.Nominal, &d.Minus, &d.Plus} {
			text := cell(2 + i)
			if semicolon {
				text = strings.Replace(text, ",", ".", 1)
			}
			v, err := strconv.ParseFloat(text, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fault.Invalid("file", "Line %d: %q is not a number.", line, cell(2+i))
			}
			*dst = v
		}
		switch strings.ToLower(cell(6)) {
		case "yes", "y", "1", "true", "x":
			d.Critical = true
		case "", "no", "n", "0", "false":
		default:
			return nil, fault.Invalid("file", "Line %d: critical must be yes or no.", line)
		}
		if err := validDimension(d); err != nil {
			f, _ := fault.As(err)
			return nil, fault.Invalid("file", "Line %d: %s", line, f.Message)
		}
		if key := strings.ToLower(d.Name); seen[key] {
			return nil, fault.Invalid("file", "Line %d: %s is in the table twice.", line, d.Name)
		} else {
			seen[key] = true
		}
		if out = append(out, d); len(out) > maxImport {
			return nil, fault.Invalid("file", "A table can have at most %d dimensions.", maxImport)
		}
	}
	if len(out) == 0 {
		return nil, fault.Invalid("file", "The table has no dimensions.")
	}
	return out, nil
}

// ImportDimensions writes a whole table into a draft, all or nothing.
func (s *Service) ImportDimensions(actor string, specID int64, raw string) (int, error) {
	list, err := ParseDimensions(raw)
	if err != nil {
		return 0, err
	}
	return len(list), s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draft(tx, specID); err != nil {
			return err
		}
		for _, d := range list {
			if err := s.putDimension(tx, specID, d); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "dimensions imported", "spec", specID, fmt.Sprintf("%d dimensions", len(list)))
	})
}

// SetLayer adds a layer at a position of a draft, or replaces the one there.
func (s *Service) SetLayer(actor string, specID int64, in Layer) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draft(tx, specID); err != nil {
			return err
		}
		m, err := s.materials.Get(tx, in.MaterialID)
		if err != nil {
			return err
		}
		if !m.Active {
			return fault.Invalid("material_id", "%s is not in use any more.", m.Code)
		}
		if in.Mode == ByWeight {
			in.Area = 0
		} else if in.Area <= 0 {
			return fault.Invalid("area", "Give the area of one piece in cm², without trim waste.")
		}
		if in.Mode == ByThickness && m.Density <= 0 {
			return fault.Invalid("mode", "%s has no density, so a thickness cannot be turned into a weight.", m.Code)
		}
		in.SpecID, in.Density = specID, m.Density
		old, found := s.layers.First(tx, func(l Layer) bool { return l.SpecID == specID && l.Position == in.Position })
		if found {
			in.Meta = old.Meta
			err = s.layers.Update(tx, &in)
		} else {
			err = s.layers.Insert(tx, &in)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "layer set", "spec", specID, fmt.Sprintf("%d: %s, %s", in.Position, m.Label(), in.Amount()))
	})
}

// RemoveLayer takes a layer off a draft.
func (s *Service) RemoveLayer(actor string, specID, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.draft(tx, specID); err != nil {
			return err
		}
		l, err := s.layers.Get(tx, id)
		if err != nil {
			return err
		}
		if l.SpecID != specID {
			return store.ErrNotFound
		}
		if err := s.layers.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "layer removed", "spec", specID, fmt.Sprintf("position %d", l.Position))
	})
}

// Submit sends a draft to review.
func (s *Service) Submit(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		if s.dimensions.Count(tx, func(d Dimension) bool { return d.SpecID == id }) == 0 {
			return fault.Invalid("", "Add at least one dimension first.")
		}
		if s.layers.Count(tx, func(l Layer) bool { return l.SpecID == id }) == 0 {
			return fault.Invalid("", "Add at least one material first.")
		}
		x.Status, x.SubmittedBy, x.SubmittedAt, x.Returned = SpecReview, actor, time.Now().UTC(), ""
		if err := s.specs.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "submitted", "spec", id, "")
	})
}

func (s *Service) inReview(tx *store.Tx, id int64) (Spec, error) {
	x, err := s.specs.Get(tx, id)
	if err == nil && x.Status != SpecReview {
		err = fault.Invalid("", "%s is not in review.", x.Rev())
	}
	return x, err
}

// Approve releases a revision from a date on. The person who submitted it
// cannot approve it.
func (s *Service) Approve(actor string, id int64, from time.Time) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.inReview(tx, id)
		if err != nil {
			return err
		}
		if x.SubmittedBy == actor {
			return fault.Invalid("", "You submitted this revision, so someone else has to approve it.")
		}
		if from.Before(Today()) {
			return fault.Invalid("effective", "The effective date is in the past.")
		}
		for _, y := range s.specs.List(tx, func(y Spec) bool { return y.ComponentID == x.ComponentID && y.Status == SpecApproved }) {
			if y.EffectiveFrom.After(from) {
				return fault.Invalid("effective", "%s takes effect on %s. This revision cannot start before it.", y.Rev(), day(y.EffectiveFrom))
			}
		}
		x.Status, x.ApprovedBy, x.ApprovedAt, x.EffectiveFrom = SpecApproved, actor, time.Now().UTC(), from
		if err := s.specs.Update(tx, &x); err != nil {
			return err
		}
		if err := s.audit.Add(tx, actor, "revision approved", "component", x.ComponentID, x.Rev()+", in force from "+day(from)); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "approved", "spec", id, "in force from "+day(from))
	})
}

// SendBack returns a revision in review to its author.
func (s *Service) SendBack(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.inReview(tx, id)
		if err != nil {
			return err
		}
		x.Status, x.Returned = SpecDraft, actor+": "+reason
		if err := s.specs.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "sent back", "spec", id, reason)
	})
}

// Withdraw stops a revision that is not yet in force. Its number is not used
// again.
func (s *Service) Withdraw(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.specs.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Status == SpecWithdrawn {
			return fault.Invalid("", "%s is already withdrawn.", x.Rev())
		}
		if x.Status == SpecApproved && !x.EffectiveFrom.After(Today()) {
			return fault.Invalid("", "%s has been in force. Replace it with a new revision or retire the component.", x.Rev())
		}
		x.Status = SpecWithdrawn
		if err := s.specs.Update(tx, &x); err != nil {
			return err
		}
		if err := s.audit.Add(tx, actor, "revision withdrawn", "component", x.ComponentID, x.Rev()+": "+reason); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "withdrawn", "spec", id, reason)
	})
}

// Difference is one line of a comparison between two revisions.
type Difference struct {
	Part, Name, Old, New string
}

// Kind is the badge colour; Change is the change in words.
func (d Difference) Kind() string {
	switch d.Change() {
	case "Added":
		return "good"
	case "Removed":
		return "bad"
	}
	return "warn"
}

// Change says what happened to the line.
func (d Difference) Change() string {
	switch {
	case d.Old == "":
		return "Added"
	case d.New == "":
		return "Removed"
	}
	return "Changed"
}

// Comparison is the difference between two revisions of a component.
type Comparison struct {
	Old, New    SpecView
	Differences []Difference
}

// WeightChange is (new - old) / old weight x 100, or 0 without an old weight.
func (c Comparison) WeightChange() float64 {
	if c.Old.Weight <= 0 {
		return 0
	}
	return (c.New.Weight - c.Old.Weight) / c.Old.Weight * 100
}

func contents(v SpecView) (keys [][2]string, values map[[2]string]string) {
	values = make(map[[2]string]string)
	add := func(part, name, value string) {
		if value == "" {
			return
		}
		k := [2]string{part, name}
		keys = append(keys, k)
		values[k] = value
	}
	add("General", "Drawing", v.Drawing)
	add("General", "Storage", v.Storage)
	if v.ShelfMonths > 0 {
		add("General", "Shelf life", fmt.Sprintf("%d months", v.ShelfMonths))
	}
	add("General", "Notes", v.Notes)
	for _, d := range v.Dimensions {
		text := d.Text()
		if d.Method != "" {
			text += ", " + d.Method
		}
		if d.Critical {
			text += ", critical"
		}
		add("Dimension", d.Name, text)
	}
	for _, l := range v.Structure {
		text := l.Material.Label() + ", " + l.Amount()
		if l.Mode != ByWeight {
			text += fmt.Sprintf(", %g cm²", l.Area)
		}
		add("Material", fmt.Sprintf("Position %d", l.Position), text)
	}
	return keys, values
}

// Compare lists what changed from one revision of a component to another.
func (s *Service) Compare(oldID, newID int64) (Comparison, error) {
	var c Comparison
	var err error
	if c.Old, err = s.SpecByID(oldID); err != nil {
		return c, err
	}
	if c.New, err = s.SpecByID(newID); err != nil {
		return c, err
	}
	if c.Old.ComponentID != c.New.ComponentID {
		return c, store.ErrNotFound
	}
	oldKeys, oldValues := contents(c.Old)
	newKeys, newValues := contents(c.New)
	for _, k := range oldKeys {
		if oldValues[k] != newValues[k] {
			c.Differences = append(c.Differences, Difference{Part: k[0], Name: k[1], Old: oldValues[k], New: newValues[k]})
		}
	}
	for _, k := range newKeys {
		if _, known := oldValues[k]; !known {
			c.Differences = append(c.Differences, Difference{Part: k[0], Name: k[1], New: newValues[k]})
		}
	}
	return c, nil
}

// Specs lists revisions, newest first, by state today.
func (s *Service) Specs(q, state string) ([]SpecRow, error) {
	var out []SpecRow
	err := s.db.View(func(tx *store.Tx) error {
		list := s.specRows(tx, nil)
		for n := len(list) - 1; n >= 0; n-- {
			if r := list[n]; (state == "" || r.State == state) && has(r.Component.Label()+" "+r.Change+" "+r.Drawing, q) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}
