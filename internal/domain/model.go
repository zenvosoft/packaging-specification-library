// Package domain holds the rules of a packaging specification library:
// components with controlled revisions, the materials and dimensions of each
// revision, approved suppliers, lot checks and pack formats. It knows nothing
// about HTTP.
package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"zenvosoft.com/packaging-specification-library/internal/platform/audit"
	"zenvosoft.com/packaging-specification-library/internal/platform/store"
)

// Stored states of a revision. Whether an approved revision is scheduled,
// current or superseded follows from the dates, see StateScheduled.
const (
	SpecDraft     = "draft"
	SpecReview    = "review"
	SpecApproved  = "approved"
	SpecWithdrawn = "withdrawn"
)

// States worked out for approved revisions.
const (
	StateScheduled  = "scheduled"
	StateCurrent    = "current"
	StateSuperseded = "superseded"
)

// States of a supplier for one component.
const (
	SourceTrial     = "trial"
	SourceApproved  = "approved"
	SourceSuspended = "suspended"
)

// Results of a lot check.
const (
	CheckAccepted   = "accepted"
	CheckRejected   = "rejected"
	CheckConcession = "concession" // out of tolerance, accepted by a supervisor
)

// How the amount of a material is given.
const (
	ByGrammage  = "gsm"     // g/m2, for paper and board
	ByThickness = "microns" // thickness x density, for film and foil
	ByWeight    = "weight"  // g per piece, for moulded and blown parts
)

// What a component is counted against in a pack format.
const (
	PerUnit   = "unit"
	PerCase   = "case"
	PerPallet = "pallet"
)

// CertificateWarning is how early an expiring supplier certificate is shown.
const CertificateWarning = 60 * 24 * time.Hour

// Supplier makes packaging components.
type Supplier struct {
	store.Meta
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Site        string    `json:"site"`
	Contact     string    `json:"contact"`
	Email       string    `json:"email"`
	Phone       string    `json:"phone"`
	Certificate string    `json:"certificate"`
	CertExpires time.Time `json:"cert_expires"` // last valid day; zero = not recorded
	Active      bool      `json:"active"`
}

// Label is the code and name.
func (s Supplier) Label() string { return s.Code + " " + s.Name }

// CertExpired reports whether a recorded certificate has run out.
func (s Supplier) CertExpired() bool { return !s.CertExpires.IsZero() && s.CertExpires.Before(Today()) }

// CertSoon reports whether the certificate runs out within the warning time.
func (s Supplier) CertSoon() bool {
	return !s.CertExpires.IsZero() && !s.CertExpired() && s.CertExpires.Before(Today().Add(CertificateWarning))
}

// Material is a raw material that layers are made of.
type Material struct {
	store.Meta
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Family   string  `json:"family"`   // reporting group: paper, plastic, glass ...
	Density  float64 `json:"density"`  // g/cm3, needed for thickness only
	Recycled float64 `json:"recycled"` // recycled content in percent
	Mark     string  `json:"mark"`     // identification code printed on the pack
	Active   bool    `json:"active"`
}

// Label is the code and name.
func (m Material) Label() string { return m.Code + " " + m.Name }

// Component is one packaging part, for example a bottle or a shipping case.
type Component struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Level  string `json:"level"` // primary, secondary, tertiary
	Kind   string `json:"kind"`
	Owner  string `json:"owner"`
	Active bool   `json:"active"`
}

// Label is the code and name.
func (c Component) Label() string { return c.Code + " " + c.Name }

// Spec is one revision of a component's specification.
type Spec struct {
	store.Meta
	ComponentID   int64     `json:"component_id"`
	Number        int64     `json:"number"`
	Status        string    `json:"status"`
	Change        string    `json:"change"` // what changed and why
	Drawing       string    `json:"drawing"`
	Storage       string    `json:"storage"`
	ShelfMonths   int64     `json:"shelf_months"`
	Notes         string    `json:"notes"`
	Author        string    `json:"author"`
	SubmittedBy   string    `json:"submitted_by"`
	SubmittedAt   time.Time `json:"submitted_at"`
	ApprovedBy    string    `json:"approved_by"`
	ApprovedAt    time.Time `json:"approved_at"`
	EffectiveFrom time.Time `json:"effective_from"` // local date
	Returned      string    `json:"returned"`       // reason the reviewer sent it back
}

// Rev is the printed revision number.
func (s Spec) Rev() string { return fmt.Sprintf("Rev %d", s.Number) }

// Editable reports whether the content may still change.
func (s Spec) Editable() bool { return s.Status == SpecDraft }

// Dimension is one measured property with its limits.
type Dimension struct {
	store.Meta
	SpecID   int64   `json:"spec_id"`
	Name     string  `json:"name"`
	Unit     string  `json:"unit"`
	Nominal  float64 `json:"nominal"`
	Minus    float64 `json:"minus"`
	Plus     float64 `json:"plus"`
	Method   string  `json:"method"`
	Critical bool    `json:"critical"`
}

// Low is nominal - lower tolerance.
func (d Dimension) Low() float64 { return round6(d.Nominal - d.Minus) }

// High is nominal + upper tolerance.
func (d Dimension) High() float64 { return round6(d.Nominal + d.Plus) }

// Within reports whether a reading is inside the limits. The limits are allowed.
func (d Dimension) Within(v float64) bool { return v >= d.Low()-1e-9 && v <= d.High()+1e-9 }

// Text is the dimension as printed, such as "210 -1/+1.5 mm".
func (d Dimension) Text() string {
	tol := fmt.Sprintf("-%g/+%g", d.Minus, d.Plus)
	if d.Minus == d.Plus {
		tol = fmt.Sprintf("±%g", d.Plus)
	}
	return strings.TrimSpace(fmt.Sprintf("%g %s %s", d.Nominal, tol, d.Unit))
}

// Layer is one material in the structure of a component, from outside to inside.
type Layer struct {
	store.Meta
	SpecID     int64   `json:"spec_id"`
	Position   int64   `json:"position"`
	MaterialID int64   `json:"material_id"`
	Purpose    string  `json:"purpose"`
	Mode       string  `json:"mode"`
	Value      float64 `json:"value"`   // g/m2, micrometres or g, by mode
	Area       float64 `json:"area"`    // cm2 per piece; not used for weight
	Density    float64 `json:"density"` // copied from the material when the layer was saved
}

// Grams is the weight of this material in one piece.
//
//	grammage:  g/m2 x cm2 / 10,000
//	thickness: micrometres / 10,000 x cm2 x g/cm3
//	weight:    as entered
func (l Layer) Grams() float64 {
	switch l.Mode {
	case ByGrammage:
		return l.Value * l.Area / 10000
	case ByThickness:
		return l.Value / 10000 * l.Area * l.Density
	}
	return l.Value
}

// Amount is the amount as entered, with its unit.
func (l Layer) Amount() string {
	switch l.Mode {
	case ByGrammage:
		return fmt.Sprintf("%g g/m²", l.Value)
	case ByThickness:
		return fmt.Sprintf("%g µm", l.Value)
	}
	return fmt.Sprintf("%g g per piece", l.Value)
}

// Source is a supplier for one component.
type Source struct {
	store.Meta
	ComponentID int64   `json:"component_id"`
	SupplierID  int64   `json:"supplier_id"`
	ItemNumber  string  `json:"item_number"` // the supplier's own number
	Status      string  `json:"status"`
	LeadDays    int64   `json:"lead_days"`
	MinOrder    int64   `json:"min_order"`
	Price       float64 `json:"price"` // per 1,000 pieces
	Reason      string  `json:"reason"`
}

// Ack is a supplier's confirmation that it works to a revision.
type Ack struct {
	store.Meta
	SourceID int64     `json:"source_id"`
	SpecID   int64     `json:"spec_id"`
	Person   string    `json:"person"` // who confirmed at the supplier
	Date     time.Time `json:"date"`
	By       string    `json:"by"`
}

// Check is the inspection of one delivered lot or sample.
type Check struct {
	store.Meta
	ComponentID  int64  `json:"component_id"`
	SpecID       int64  `json:"spec_id"`
	SupplierID   int64  `json:"supplier_id"`
	Lot          string `json:"lot"`
	Result       string `json:"result"`
	CriticalFail bool   `json:"critical_fail"`
	Note         string `json:"note"`
	By           string `json:"by"`
	DecidedBy    string `json:"decided_by"`
	DecisionNote string `json:"decision_note"`
	Ref          string `json:"ref"` // reference of the calling system, unique when set
}

// ResultText is the result in words.
func (c Check) ResultText() string { return word(c.Result) }

// ResultKind is the badge colour.
func (c Check) ResultKind() string { return colour(c.Result) }

// Reading holds the measured values of one dimension.
type Reading struct {
	store.Meta
	CheckID     int64     `json:"check_id"`
	DimensionID int64     `json:"dimension_id"`
	Values      []float64 `json:"values"`
}

// Format is a sellable pack: what goes around one unit, one case, one pallet.
type Format struct {
	store.Meta
	SKU           string  `json:"sku"`
	Name          string  `json:"name"`
	NetGrams      float64 `json:"net_grams"` // product in one unit
	AnnualUnits   int64   `json:"annual_units"`
	UnitsPerCase  int64   `json:"units_per_case"`
	CaseLength    float64 `json:"case_length"` // outside, mm
	CaseWidth     float64 `json:"case_width"`
	CaseHeight    float64 `json:"case_height"`
	CasesPerLayer int64   `json:"cases_per_layer"`
	Layers        int64   `json:"layers"`
	PalletLength  float64 `json:"pallet_length"` // mm
	PalletWidth   float64 `json:"pallet_width"`
	PalletHeight  float64 `json:"pallet_height"` // empty pallet
	PalletKg      float64 `json:"pallet_kg"`     // empty pallet
	MaxHeight     float64 `json:"max_height"`    // loaded, mm
	MaxKg         float64 `json:"max_kg"`        // loaded
	Active        bool    `json:"active"`
}

// Label is the SKU and name.
func (f Format) Label() string { return f.SKU + " " + f.Name }

// CasesPerPallet is cases per layer x layers.
func (f Format) CasesPerPallet() int64 { return f.CasesPerLayer * f.Layers }

// UnitsPerPallet is units per case x cases per pallet.
func (f Format) UnitsPerPallet() int64 { return f.UnitsPerCase * f.CasesPerPallet() }

// LoadHeight is empty pallet + layers x case height, in mm.
func (f Format) LoadHeight() float64 { return f.PalletHeight + float64(f.Layers)*f.CaseHeight }

// AreaUse is the share of the pallet surface that the cases cover, in percent.
func (f Format) AreaUse() float64 {
	area := f.PalletLength * f.PalletWidth
	if area <= 0 {
		return 0
	}
	return float64(f.CasesPerLayer) * f.CaseLength * f.CaseWidth / area * 100
}

// FormatLine is a component used in a pack format.
type FormatLine struct {
	store.Meta
	FormatID    int64   `json:"format_id"`
	ComponentID int64   `json:"component_id"`
	Qty         float64 `json:"qty"`
	Per         string  `json:"per"`
}

// Service holds the tables and applies the rules.
type Service struct {
	db    *store.DB
	audit *audit.Log

	suppliers   *store.Table[Supplier, *Supplier]
	materials   *store.Table[Material, *Material]
	components  *store.Table[Component, *Component]
	specs       *store.Table[Spec, *Spec]
	dimensions  *store.Table[Dimension, *Dimension]
	layers      *store.Table[Layer, *Layer]
	sources     *store.Table[Source, *Source]
	acks        *store.Table[Ack, *Ack]
	checks      *store.Table[Check, *Check]
	readings    *store.Table[Reading, *Reading]
	formats     *store.Table[Format, *Format]
	formatLines *store.Table[FormatLine, *FormatLine]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db:          db,
		audit:       log,
		suppliers:   store.NewTable[Supplier](db, "suppliers"),
		materials:   store.NewTable[Material](db, "materials"),
		components:  store.NewTable[Component](db, "components"),
		specs:       store.NewTable[Spec](db, "specs"),
		dimensions:  store.NewTable[Dimension](db, "dimensions"),
		layers:      store.NewTable[Layer](db, "layers"),
		sources:     store.NewTable[Source](db, "sources"),
		acks:        store.NewTable[Ack](db, "acknowledgements"),
		checks:      store.NewTable[Check](db, "checks"),
		readings:    store.NewTable[Reading](db, "readings"),
		formats:     store.NewTable[Format](db, "formats"),
		formatLines: store.NewTable[FormatLine](db, "format_lines"),
	}
}

// Today is local midnight at the start of the current day.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

var words = map[string]string{
	SpecDraft: "Draft", SpecReview: "In review", SpecApproved: "Approved", SpecWithdrawn: "Withdrawn",
	StateScheduled: "Approved, not yet in force", StateCurrent: "In force", StateSuperseded: "Superseded",
	SourceTrial: "Trial", SourceSuspended: "Suspended",
	CheckAccepted: "Accepted", CheckRejected: "Rejected", CheckConcession: "Accepted by concession",
}

var colours = map[string]string{
	SpecDraft: "info", SpecReview: "warn", SpecApproved: "good", StateScheduled: "info", StateCurrent: "good",
	SourceTrial: "info", SourceSuspended: "bad",
	CheckAccepted: "good", CheckRejected: "bad", CheckConcession: "warn",
}

func word(key string) string { return words[key] }

func colour(key string) string {
	if c := colours[key]; c != "" {
		return c
	}
	return "muted"
}

// has is a case-insensitive "contains" for searches.
func has(text, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

// code normalises codes and lot numbers.
func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// round6 removes the noise of binary fractions from limits and results.
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func day(t time.Time) string { return t.Local().Format("2 Jan 2006") }
