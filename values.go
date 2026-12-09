package documents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The values a template reads (PRD 12.5). Every 1.x token keeps its name and text; the
// matter's records come as objects beside them: matter, client, parties,
// parties_by_role, firm, attorney, today, served_party and answers.
//
// Values are plain data: text, true or false, whole numbers, decimals, none, lists and
// objects. Dates are ISO text (YYYY-MM-DD) and lists are lists. A field the viewer
// can't read under walls or attorney-only rules is left out of its object, never
// blanked, so a template that uses it stops with the name instead of printing an empty
// space. Everything is read through the core's API as the viewer, so the core's walls
// and redaction decide what the module sees.

// Object roots a template can read, beside the 1.x token names.
const (
	valMatter        = "matter"
	valClient        = "client"
	valParties       = "parties"
	valPartiesByRole = "parties_by_role"
	valFirm          = "firm"
	valAttorney      = "attorney"
	valToday         = "today"
	valServedParty   = "served_party"
	valAnswers       = "answers"
	valFilingDate    = "filing_date"
)

// objectRoots are the names the value builder fills as objects or ISO dates.
var objectRoots = []string{valMatter, valClient, valParties, valPartiesByRole, valFirm, valAttorney, valToday,
	valServedParty, valAnswers, valFilingDate}

func isObjectRoot(name string) bool {
	for _, r := range objectRoots {
		if r == name {
			return true
		}
	}
	return false
}

// buildValues makes the values for one run from what resolve read, reading each
// party's contact details as the viewer. It stores nothing.
func (s *Server) buildValues(ctx context.Context, v viewer, res *resolution) (map[string]any, error) {
	out := map[string]any{}
	for name, r := range res.Values {
		out[name] = r.Value
	}
	b := valueBuilder{s: s, ctx: ctx, v: v, res: res}

	matter, err := b.matter()
	if err != nil {
		return nil, err
	}
	out[valMatter] = matter

	labels, err := b.roleLabels()
	if err != nil {
		return nil, err
	}
	parties := []any{}
	byRole := map[string]any{}
	var client, served any
	for _, p := range res.allParties {
		obj, err := b.party(p, labels, nil)
		if err != nil {
			return nil, err
		}
		parties = append(parties, obj)
		list, _ := byRole[p.Role].([]any)
		byRole[p.Role] = append(list, obj)
		// A role with spaces, such as "opposing party", is also reachable as
		// parties_by_role.opposing_party.
		if alias := strings.ReplaceAll(p.Role, " ", "_"); alias != p.Role {
			list, _ := byRole[alias].([]any)
			byRole[alias] = append(list, obj)
		}
		if res.client != nil && p.ID == res.client.ID {
			client = obj
		}
	}
	if res.served != nil {
		addr, err := b.serviceAddress(*res.served)
		if err != nil {
			return nil, err
		}
		if served, err = b.party(*res.served, labels, addr); err != nil {
			return nil, err
		}
	}
	out[valParties] = parties
	out[valPartiesByRole] = byRole
	out[valClient] = client
	out[valServedParty] = served
	out[valFirm] = map[string]any{
		"name": res.firm.Name, "short_name": res.firm.ShortName, "address": res.firm.Address, "phone": res.firm.Phone,
		"email": res.firm.Email, "website": res.firm.Website, "time_zone": res.Zone.String(),
	}
	out[valAttorney] = b.attorney()
	out[valToday] = res.Today.Format(time.DateOnly)
	out[valFilingDate] = res.filingDate.Format(time.DateOnly)
	out[valAnswers] = map[string]any{}
	return out, nil
}

type valueBuilder struct {
	s   *Server
	ctx context.Context
	v   viewer
	res *resolution
}

func (b valueBuilder) tok() string { return b.v.Token }

func (b valueBuilder) matter() (map[string]any, error) {
	m := b.res.Matter
	areaName := any(nil)
	if m.PracticeAreaID != "" {
		areas, err := listAll[area](b.ctx, b.s, "/api/v1/practice-areas", nil, b.tok())
		if err != nil {
			return nil, err
		}
		for _, a := range areas {
			if a.ID == m.PracticeAreaID {
				areaName = a.Name
			}
		}
	}
	return map[string]any{
		"number": m.Number, "name": m.Name, "case_number": m.CaseNumber, "court": m.Court,
		"county": b.res.Values["matter_county"].Value, "client_position": m.ClientPosition, "practice_area": areaName,
		"opened_on": isoDate(m.OpenedOn), "custom": b.custom(b.res.cfDefs["matter"], m.CustomFields),
	}, nil
}

func (b valueBuilder) roleLabels() (map[string]string, error) {
	roles, err := listAll[struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}](b.ctx, b.s, "/api/v1/party-roles", nil, b.tok())
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range roles {
		out[r.Key] = r.Label
	}
	return out, nil
}

func (b valueBuilder) serviceAddress(p coreParty) (*coreAddress, error) {
	if p.ServiceAddressID == nil || *p.ServiceAddressID == "" {
		return nil, nil
	}
	var a coreAddress
	if err := b.s.call(b.ctx, http.MethodGet, "/api/v1/contact-addresses/"+url.PathEscape(*p.ServiceAddressID), b.tok(), nil, &a); err != nil {
		if isStatus(err, http.StatusNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &a, nil
}

// party is one party as an object: its role, the role's label, whether it is the
// primary party in that role, and its contact's fields. A contact the core hid from the
// viewer gives the role fields only. addr, when set, is the address to use (a served
// party's service address).
func (b valueBuilder) party(p coreParty, labels map[string]string, addr *coreAddress) (map[string]any, error) {
	label := labels[p.Role]
	if label == "" {
		label = p.Role
	}
	obj := map[string]any{"role": p.Role, "role_label": label, "primary": p.Primary}
	c, ok := b.res.contacts[p.ContactID]
	if !ok {
		return obj, nil
	}
	fields, err := b.contact(c, addr)
	if err != nil {
		return nil, err
	}
	for k, v := range fields {
		obj[k] = v
	}
	return obj, nil
}

// contact is a contact's fields, read as the viewer.
func (b valueBuilder) contact(c coreContact, addr *coreAddress) (map[string]any, error) {
	if addr == nil {
		a, err := b.s.currentAddress(b.ctx, b.tok(), c.ID)
		if err != nil {
			return nil, err
		}
		addr = &a
	}
	emails, err := listAll[coreEmail](b.ctx, b.s, "/api/v1/contact-emails", url.Values{"contact_id": {c.ID}}, b.tok())
	if err != nil {
		return nil, err
	}
	phones, err := listAll[corePhone](b.ctx, b.s, "/api/v1/contact-phones", url.Values{"contact_id": {c.ID}}, b.tok())
	if err != nil {
		return nil, err
	}
	aka := []any{}
	for _, a := range c.AlsoKnownAs {
		aka = append(aka, a)
	}
	out := map[string]any{
		"kind": c.Kind, "full_name": c.FullName, "first_name": c.GivenName, "middle_name": c.MiddleName,
		"last_name": c.FamilyName, "suffix": c.Suffix, "preferred_name": c.PreferredName,
		"organization_name": c.OrganizationName, "also_known_as": aka,
		"address_line_1": addr.Line1, "address_line_2": addr.Line2, "city": addr.City, "state": addr.Region,
		"zip": addr.PostalCode, "address": oneLine(*addr),
		"email": currentEmail(emails), "phone": currentPhone(phones), "birth_date": isoDate(&c.DateOfBirth),
		"custom": b.custom(b.res.cfDefs["contact"], c.CustomFields),
	}
	// Gender and pronouns only when the contact has them, as custom fields of those keys.
	for _, key := range []string{"gender", "pronouns"} {
		for _, f := range c.CustomFields {
			if f.Key == key && !redacted(f.Value) {
				if s := strings.TrimSpace(textOf(f.Value)); s != "" {
					out[key] = s
				}
			}
		}
	}
	if id, ok := b.identifier(c.Identifier); ok {
		out["identifier"] = id
	}
	return out, nil
}

// identifier reads the attorney-only SSN or EIN. The core sends it only to a viewer
// allowed to read it; to anyone else it sends nothing or {"redacted": true}, and the
// field is left undefined so a template using it stops. A viewer who may read it and a
// contact with none gives none.
func (b valueBuilder) identifier(raw json.RawMessage) (any, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		return text, true
	}
	var shown struct {
		Redacted bool    `json:"redacted"`
		Value    *string `json:"value"`
	}
	if json.Unmarshal(raw, &shown) == nil && len(raw) > 0 && raw[0] == '{' {
		if shown.Redacted {
			return nil, false
		}
		if shown.Value != nil && *shown.Value != "" {
			return *shown.Value, true
		}
	}
	// Empty: the core sends the same empty field for "none on file" and "not yours to
	// read", so only a viewer the core's attorney-only rule lets read it gets none.
	if b.v.has("attorney", "admin") {
		return nil, true
	}
	return nil, false
}

// attorney is the responsible attorney, or none when the matter has none.
func (b valueBuilder) attorney() any {
	m := b.res.Matter
	if m.ResponsibleAttorneyUserID == nil || *m.ResponsibleAttorneyUserID == "" {
		return nil
	}
	val := func(n string) string { return b.res.Values[n].Value }
	return map[string]any{
		"name": val("attorney_name"), "last_name": val("attorney_last_name"), "bar_number": val("attorney_bar_number"),
		"bar_state": val("attorney_bar_state"), "courtesy_name": val("attorney_courtesy_name"),
		"signature_line": val("attorney_signature_line"), "for_role": val("attorney_for_role"),
	}
}

// custom is a record's custom fields keyed by field key: every active field, none when
// it has no value. Numbers are whole numbers or decimals, money a decimal, dates ISO text, yes or no true or
// false, and the rest text. A redacted value is left out.
func (b valueBuilder) custom(defs map[string]coreCFDef, values []cfValue) map[string]any {
	out := map[string]any{}
	for key := range defs {
		out[key] = nil
	}
	for _, f := range values {
		d, ok := defs[f.Key]
		if !ok {
			continue
		}
		if redacted(f.Value) {
			delete(out, f.Key)
			continue
		}
		out[f.Key] = customValue(d, f.Value)
	}
	return out
}

func customValue(d coreCFDef, v any) any {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(textOf(v))
	switch d.FieldType {
	case "number":
		if n, err := strconv.ParseFloat(s, float64Bits); err == nil {
			return number(n)
		}
	case "money":
		// Money is a decimal, as a money answer is.
		if n, err := strconv.ParseFloat(s, float64Bits); err == nil {
			return n
		}
	case "boolean":
		if t, ok := v.(bool); ok {
			return t
		}
		switch strings.ToLower(s) {
		case "true", "yes":
			return true
		case "false", "no":
			return false
		}
	case "date":
		return isoDate(&s)
	}
	if s == "" {
		return nil
	}
	return s
}

func textOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, float64Bits)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// redacted reports whether a value is the core's attorney-only redaction marker.
func redacted(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	r, _ := m["redacted"].(bool)
	return r
}

// isoDate is an ISO date (YYYY-MM-DD), or none when there is no date.
func isoDate(s *string) any {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	t := strings.TrimSpace(*s)
	if len(t) >= len(time.DateOnly) {
		if d, err := time.Parse(time.DateOnly, t[:len(time.DateOnly)]); err == nil {
			return d.Format(time.DateOnly)
		}
	}
	return t
}

func currentEmail(list []coreEmail) string {
	best := ""
	for _, e := range list {
		if e.EffectiveTo != nil && *e.EffectiveTo != "" {
			continue
		}
		if e.Primary {
			return e.Email
		}
		if best == "" {
			best = e.Email
		}
	}
	return best
}

func currentPhone(list []corePhone) string {
	best := ""
	for _, p := range list {
		if p.EffectiveTo != nil && *p.EffectiveTo != "" {
			continue
		}
		if p.Primary {
			return p.E164
		}
		if best == "" {
			best = p.E164
		}
	}
	return best
}
