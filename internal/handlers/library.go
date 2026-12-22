package handlers

import (
	"zenvosoft.com/packaging-specification-library/internal/domain"
	"zenvosoft.com/packaging-specification-library/internal/platform/web"
)

var levelOptions = []web.Option{
	{Value: "primary", Label: "Primary (touches the product)"},
	{Value: "secondary", Label: "Secondary (groups or presents units)"},
	{Value: "tertiary", Label: "Tertiary (transport)"},
}

var kindOptions = []web.Option{
	{Value: "bottle", Label: "Bottle or jar"},
	{Value: "closure", Label: "Cap or closure"},
	{Value: "tube", Label: "Tube or canister"},
	{Value: "film", Label: "Film, pouch or sachet"},
	{Value: "label", Label: "Label or sleeve"},
	{Value: "carton", Label: "Folding carton"},
	{Value: "leaflet", Label: "Leaflet"},
	{Value: "case", Label: "Shipping case or tray"},
	{Value: "wrap", Label: "Stretch or shrink film"},
	{Value: "pallet", Label: "Pallet or layer pad"},
	{Value: "other", Label: "Other"},
}

var stateOptions = []web.Option{
	{Value: "nospec", Label: "No revision in force"},
	{Value: "nosupplier", Label: "No supplier ready"},
	{Value: "single", Label: "Single source"},
	{Value: "open", Label: "Revision in work"},
	{Value: "retired", Label: "Retired"},
}

func (s *server) components(c *web.Ctx) ([]domain.ComponentRow, error) {
	return s.svc.Components(domain.ComponentFilter{Q: c.Query("q"), Level: c.Query("level"), Kind: c.Query("kind"), State: c.Query("state")})
}

type componentListPage struct {
	F                     *web.Form
	Rows                  []domain.ComponentRow
	Pager                 web.Pager
	Levels, Kinds, States []web.Option
	Export                string
}

// KindName is the kind in words.
func (componentListPage) KindName(key string) string { return optionLabel(kindOptions, key) }

func (s *server) componentList(c *web.Ctx) error {
	rows, err := s.components(c)
	if err != nil {
		return err
	}
	d := componentListPage{
		F: filters(c, "q", "level", "kind", "state"), Levels: levelOptions, Kinds: kindOptions, States: stateOptions,
		Export: exportLink(c, "/components/export.csv"),
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("components", "Components", d)
}

func (s *server) componentExport(c *web.Ctx) error {
	rows, err := s.components(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		rev, weight, from := "", "", ""
		if r.Current.ID != 0 {
			rev, weight, from = whole(r.Current.Number), fixed(r.Current.Weight, 3), web.FormatDate(r.Current.EffectiveFrom)
		}
		out = append(out, []string{
			r.Code, r.Name, r.Level, optionLabel(kindOptions, r.Kind), r.Owner, rev, from, weight,
			whole(int64(r.Sources)), whole(int64(r.Ready)), r.StatusText(),
		})
	}
	return c.CSV("packaging-components.csv", []string{
		"code", "name", "level", "kind", "owner", "revision", "in_force_from", "weight_g", "suppliers", "suppliers_ready", "status",
	}, out)
}

type componentPage struct {
	domain.ComponentView
	LevelName, KindName string
	Checks              []domain.CheckRow
	Pager               web.Pager
	F                   *web.Form
}

func (s *server) componentView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ComponentByID(id)
	if err != nil {
		return err
	}
	d := componentPage{ComponentView: v, LevelName: optionLabel(levelOptions, v.Level), KindName: optionLabel(kindOptions, v.Kind), F: web.NewForm(nil)}
	d.Checks, d.Pager = web.Paginate(c, v.Checks, 10)
	return c.Render("component", v.Label(), d)
}

type componentFormPage struct {
	recordForm
	Levels, Kinds []web.Option
}

func componentForm(f *web.Form, id int64) componentFormPage {
	return componentFormPage{recordForm: newForm(f, "component", "/components", id), Levels: levelOptions, Kinds: kindOptions}
}

func (s *server) componentNew(c *web.Ctx) error {
	return c.Render("component_form", "Add component", componentForm(web.NewForm(map[string]string{"owner": c.User.Name}), 0))
}

func (s *server) componentCreate(c *web.Ctx) error { return s.componentSave(c, 0) }

func (s *server) componentEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ComponentByID(id)
	if err != nil {
		return err
	}
	d := componentForm(web.NewForm(map[string]string{
		"code": v.Code, "name": v.Name, "level": v.Level, "kind": v.Kind, "owner": v.Owner, "active": web.Checked(v.Active),
	}), id)
	return c.Render("component_form", d.Title, d)
}

func (s *server) componentUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.componentSave(c, id)
}

func (s *server) componentSave(c *web.Ctx, id int64) error {
	f := c.Form()
	in := domain.Component{
		Code:   f.Text("code", "Code", 30, true),
		Name:   f.Text("name", "Name", 120, true),
		Level:  f.Choice("level", "Level", levelOptions, true),
		Kind:   f.Choice("kind", "Kind", kindOptions, true),
		Owner:  f.Text("owner", "Owner", 80, false),
		Active: f.Bool("active"),
	}
	return submit(c, f, "Component saved.", func() (string, error) {
		newID, err := s.svc.SaveComponent(c.Actor(), id, in)
		return path("/components/%d", newID), err
	}, func() error {
		d := componentForm(f, id)
		return c.RenderInvalid("component_form", d.Title, d)
	})
}

func (s *server) componentRevise(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	change := f.Text("change", "Reason for the change", 500, true)
	var specID int64
	if f.OK() {
		if specID, err = s.svc.Revise(c.Actor(), id, change); err != nil {
			return err
		}
	}
	return act(c, f, path("/specs/%d", specID), "New revision opened. Change it and submit it for review.", func() error { return nil })
}

var familyOptions = []web.Option{
	{Value: "paper", Label: "Paper and board"},
	{Value: "plastic", Label: "Plastic"},
	{Value: "glass", Label: "Glass"},
	{Value: "steel", Label: "Steel"},
	{Value: "aluminium", Label: "Aluminium"},
	{Value: "wood", Label: "Wood"},
	{Value: "other", Label: "Other"},
}

type materialListPage struct {
	Q     string
	Rows  []domain.Material
	Pager web.Pager
}

// FamilyName is the family in words.
func (materialListPage) FamilyName(key string) string { return optionLabel(familyOptions, key) }

func (s *server) materialList(c *web.Ctx) error {
	rows, err := s.svc.Materials(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := materialListPage{Q: c.Query("q")}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("materials", "Materials", d)
}

type materialPage struct {
	domain.MaterialView
	FamilyName string
}

func (s *server) materialView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.MaterialByID(id)
	if err != nil {
		return err
	}
	return c.Render("material", v.Label(), materialPage{MaterialView: v, FamilyName: optionLabel(familyOptions, v.Family)})
}

type materialFormPage struct {
	recordForm
	Families []web.Option
}

func materialForm(f *web.Form, id int64) materialFormPage {
	return materialFormPage{recordForm: newForm(f, "material", "/materials", id), Families: familyOptions}
}

func (s *server) materialNew(c *web.Ctx) error {
	return c.Render("material_form", "Add material", materialForm(web.NewForm(map[string]string{"active": "on"}), 0))
}

func (s *server) materialCreate(c *web.Ctx) error { return s.materialSave(c, 0) }

func (s *server) materialEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.MaterialByID(id)
	if err != nil {
		return err
	}
	d := materialForm(web.NewForm(map[string]string{
		"code": v.Code, "name": v.Name, "family": v.Family, "density": web.FormatFloat(v.Density),
		"recycled": web.FormatFloat(v.Recycled), "mark": v.Mark, "active": web.Checked(v.Active),
	}), id)
	return c.Render("material_form", d.Title, d)
}

func (s *server) materialUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.materialSave(c, id)
}

func (s *server) materialSave(c *web.Ctx, id int64) error {
	f := c.Form()
	in := domain.Material{
		Code:     f.Text("code", "Code", 30, true),
		Name:     f.Text("name", "Name", 120, true),
		Family:   f.Choice("family", "Family", familyOptions, true),
		Density:  f.Float("density", "Density", 0, 25, false),
		Recycled: f.Float("recycled", "Recycled content", 0, 100, false),
		Mark:     f.Text("mark", "Identification code", 20, false),
		Active:   f.Bool("active"),
	}
	return submit(c, f, "Material saved.", func() (string, error) {
		newID, err := s.svc.SaveMaterial(c.Actor(), id, in)
		return path("/materials/%d", newID), err
	}, func() error {
		d := materialForm(f, id)
		return c.RenderInvalid("material_form", d.Title, d)
	})
}

type supplierListPage struct {
	Q     string
	Rows  []domain.Supplier
	Pager web.Pager
}

func (s *server) supplierList(c *web.Ctx) error {
	rows, err := s.svc.Suppliers(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := supplierListPage{Q: c.Query("q")}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("suppliers", "Suppliers", d)
}

func (s *server) supplierView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SupplierByID(id)
	if err != nil {
		return err
	}
	return c.Render("supplier", v.Label(), v)
}

func (s *server) supplierNew(c *web.Ctx) error {
	return c.Render("supplier_form", "Add supplier", newForm(web.NewForm(map[string]string{"active": "on"}), "supplier", "/suppliers", 0))
}

func (s *server) supplierCreate(c *web.Ctx) error { return s.supplierSave(c, 0) }

func (s *server) supplierEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SupplierByID(id)
	if err != nil {
		return err
	}
	return c.Render("supplier_form", "Edit supplier", newForm(web.NewForm(map[string]string{
		"code": v.Code, "name": v.Name, "site": v.Site, "contact": v.Contact, "email": v.Email, "phone": v.Phone,
		"certificate": v.Certificate, "cert_expires": web.FormatDate(v.CertExpires), "active": web.Checked(v.Active),
	}), "supplier", "/suppliers", id))
}

func (s *server) supplierUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.supplierSave(c, id)
}

func (s *server) supplierSave(c *web.Ctx, id int64) error {
	f := c.Form()
	in := domain.Supplier{
		Code:        f.Text("code", "Code", 30, true),
		Name:        f.Text("name", "Name", 120, true),
		Site:        f.Text("site", "Production site", 120, false),
		Contact:     f.Text("contact", "Contact person", 100, false),
		Email:       f.Text("email", "Email", 120, false),
		Phone:       f.Text("phone", "Phone", 40, false),
		Certificate: f.Text("certificate", "Certificate", 120, false),
		CertExpires: f.Date("cert_expires", "Certificate valid until", false),
		Active:      f.Bool("active"),
	}
	if in.Certificate == "" && !in.CertExpires.IsZero() {
		f.Fail("certificate", "Name the certificate that this date belongs to.")
	}
	return submit(c, f, "Supplier saved.", func() (string, error) {
		newID, err := s.svc.SaveSupplier(c.Actor(), id, in)
		return path("/suppliers/%d", newID), err
	}, func() error {
		d := newForm(f, "supplier", "/suppliers", id)
		return c.RenderInvalid("supplier_form", d.Title, d)
	})
}
