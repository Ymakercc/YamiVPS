package main

import (
	"errors"
	"maps"
	"sort"
	"time"

	money "github.com/Ymakercc/YamiVPS/internal/billing"
)

// The ordinary desktop state receives counts and an opaque in-app notice
// only. No host link, dates, amount, provider or edit revision.
type DueSummary struct {
	Upcoming, Overdue, Review int
	Notice                    string
	SaveFailed                bool
}
type billingSession struct {
	revision string
	next     time.Time
	summary  DueSummary
}

func (b *Backend) billVersion(id string) string {
	if b.billing.revision == "" {
		b.billing.revision = randomID()
	}
	return digest([]byte(b.billing.revision + "|" + id))
}
func (b *Backend) refreshBills(now time.Time, force bool) {
	if b.data == nil || !force && now.Before(b.billing.next) {
		return
	}
	b.billing.next = now.Add(30 * time.Second)
	d := b.data.book
	var changes map[string]billRecord
	var s DueSummary
	zones := map[string]*time.Location{}
	for id, r := range d.Bills {
		loc, exists := zones[r.Zone]
		if !exists {
			loc, _ = money.Location(r.Zone)
			zones[r.Zone] = loc
		}
		if loc == nil || r.Review {
			s.Review++
			continue
		}
		due, e := money.Date(r.Due)
		if e != nil {
			s.Review++
			continue
		}
		days := money.CivilDays(due, now, loc)
		stage := billStage(days)
		if days < 0 {
			s.Overdue++
		} else if stage > 0 {
			s.Upcoming++
		}
		if stage <= r.Stage {
			continue
		}
		if changes == nil {
			changes = maps.Clone(d.Bills)
		}
		r.Stage = stage
		changes[id] = r
	}
	if s.Upcoming+s.Overdue > 0 {
		s.Notice = b.billing.summary.Notice
	}
	if changes != nil {
		d.Bills = changes
		if b.data.save(d) == nil {
			s.Notice = randomID()
		} else {
			s.SaveFailed = true
		}
	}
	b.billing.summary = s
}
func (b *Backend) invalidateBills() {
	b.billing.revision = ""
	b.refreshBills(b.now(), true)
}
func (b *Backend) DismissDue(notice string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if notice == "" || b.billing.summary.Notice != notice {
		return stale
	}
	b.billing.summary.Notice = ""
	return nil
}

type BillingPage struct {
	Available                    []string
	Revisions                    map[string]string
	Digits                       map[string]int
	Providers                    []string
	Bills                        []BillView
	Totals                       []CurrencyTotal
	Summary                      DueSummary
	Missing, Free, PendingReview int
}

func (b *Backend) Billing(month, provider, code string) (BillingPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return BillingPage{}, locked
	}
	if _, e := money.Date(month + "-01"); e != nil || !money.ValidLabel(provider) {
		return BillingPage{}, badBill
	}
	if code != "" && !money.Supports(code) {
		return BillingPage{}, money.ErrPrice
	}
	now := b.now()
	b.refreshBills(now, false)
	p := BillingPage{Revisions: map[string]string{}, Summary: b.billing.summary, Digits: money.Digits()}
	totals := map[string]*amounts{}
	providers := map[string]bool{}
	zones := map[string]*time.Location{}
	for _, h := range b.data.Hosts {
		p.Revisions[h.ID] = b.billVersion(h.ID)
		r, ok := b.data.Bills[h.ID]
		if !ok {
			p.Available = append(p.Available, h.ID)
			continue
		}
		if r.Provider != "" {
			providers[r.Provider] = true
		}
		if provider != "" && provider != r.Provider || code != "" && code != r.Currency {
			continue
		}
		v := BillView{ID: h.ID, Provider: r.Provider, Region: r.Region, Route: r.Route, Purchase: r.Purchase, Due: r.Due, Zone: r.Zone, Months: r.Months, Currency: r.Currency, Review: r.Review, Next: money.NextDate(r.Due, r.Months)}
		loc, loaded := zones[r.Zone]
		if !loaded {
			loc, _ = money.Location(r.Zone)
			zones[r.Zone] = loc
		}
		if loc != nil {
			due, _ := money.Date(r.Due)
			v.Days = money.CivilDays(due, now, loc)
			v.Stage = billStage(v.Days)
		} else {
			v.UnknownZone = true
		}
		if r.Known {
			v.Amount = money.Text(r.Minor, r.Currency)
		}
		p.Bills = append(p.Bills, v)
		if r.Review || v.UnknownZone {
			p.PendingReview++
			continue
		}
		if !r.Known {
			p.Missing++
			continue
		}
		if r.Minor == 0 {
			p.Free++
		}
		if totals[r.Currency] == nil {
			totals[r.Currency] = &amounts{}
		}
		totals[r.Currency].add(r, v.Days, month)
	}
	for name := range providers {
		p.Providers = append(p.Providers, name)
	}
	sort.Strings(p.Providers)
	for code, a := range totals {
		p.Totals = append(p.Totals, a.total(code))
	}
	sort.Slice(p.Totals, func(i, j int) bool { return p.Totals[i].Currency < p.Totals[j].Currency })
	sort.SliceStable(p.Bills, func(i, j int) bool {
		x, y := p.Bills[i], p.Bills[j]
		if (x.Review || x.UnknownZone) != (y.Review || y.UnknownZone) {
			return x.Review || x.UnknownZone
		}
		return x.Days < y.Days
	})
	return p, nil
}
func (b *Backend) checkBill(id, rev string) error {
	if !b.alive() {
		return locked
	}
	if b.busy || b.index(id) < 0 || b.billVersion(id) != rev {
		return billConflict
	}
	return nil
}
func (b *Backend) writeBill(id string, r *billRecord) error {
	d := b.data.book
	d.Bills = maps.Clone(d.Bills)
	if r == nil {
		delete(d.Bills, id)
	} else {
		if d.Bills == nil {
			d.Bills = map[string]billRecord{}
		}
		d.Bills[id] = *r
	}
	if b.data.save(d) != nil {
		return errors.New("账单未保存，请检查本机存储空间和配置容量")
	}
	b.invalidateBills()
	return nil
}
func (b *Backend) SaveBill(id, rev, raw string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.checkBill(id, rev); e != nil {
		return e
	}
	r, e := decodeBill(raw)
	if e != nil {
		return e
	}
	if old, ok := b.data.Bills[id]; ok && r.Due == old.Due && r.Zone == old.Zone {
		r.Stage = old.Stage
	}
	return b.writeBill(id, &r)
}
func (b *Backend) RenewBill(id, rev, date string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.checkBill(id, rev); e != nil {
		return e
	}
	r, ok := b.data.Bills[id]
	if !ok || r.Review {
		return billConflict
	}
	if date <= r.Due {
		return errors.New("新到期日必须晚于原到期日")
	}
	r.Due = date
	r.Stage = 0
	if e := r.validate(); e != nil {
		return e
	}
	return b.writeBill(id, &r)
}
func (b *Backend) ClearBill(id, rev string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.checkBill(id, rev); e != nil {
		return e
	}
	if _, ok := b.data.Bills[id]; !ok {
		return billConflict
	}
	return b.writeBill(id, nil)
}

type RemovalInfo struct {
	Revision          string
	HasBill           bool
	Transfers, Alerts int
}

func (b *Backend) RemovalPreview(id string) (RemovalInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return RemovalInfo{}, locked
	}
	if b.index(id) < 0 {
		return RemovalInfo{}, stale
	}
	_, has := b.data.Bills[id]
	v := RemovalInfo{Revision: b.billVersion("remove:" + id), HasBill: has}
	for _, tr := range b.data.Transfers {
		if tr.Host == id {
			v.Transfers++
		}
	}
	if t := b.tabs[id]; t != nil {
		v.Alerts, _ = t.engine.alertLevel()
	}
	return v, nil
}
