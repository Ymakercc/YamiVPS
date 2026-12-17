package main

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	money "github.com/Ymakercc/YamiVPS/internal/billing"
)

var (
	badBill      = errors.New("请核对账单字段。仅填写服务商、机房和线路等信息，勿输入凭据")
	billConflict = errors.New("档案或账单已更改，请刷新后重试")
)

type billRecord struct {
	Provider, Region, Route, Purchase, Due, Zone, Currency string
	Months                                                 int
	Known, Review                                          bool
	Minor                                                  int64
	Stage                                                  int
}

func (r billRecord) validate() error {
	if !money.ValidLabel(r.Provider) || !money.ValidLabel(r.Region) || !money.ValidLabel(r.Route) || r.Stage < 0 || r.Stage > 6 {
		return badBill
	}
	if _, e := money.Date(r.Due); e != nil {
		return money.ErrDates
	}
	if r.Purchase != "" {
		if _, e := money.Date(r.Purchase); e != nil || r.Purchase > r.Due {
			return money.ErrDates
		}
	}
	if _, e := money.Location(r.Zone); e != nil {
		return money.ErrZone
	}
	if r.Months != 1 && r.Months != 3 && r.Months != 12 {
		return money.ErrPrice
	}
	ok := money.Supports(r.Currency)
	if r.Known && (!ok || r.Minor < 0 || r.Minor > money.MaxMinor) || !r.Known && (r.Minor != 0 || r.Currency != "") {
		return money.ErrPrice
	}
	return nil
}
func (r *billRecord) UnmarshalJSON(raw []byte) error {
	type record billRecord
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode((*record)(r)) != nil {
		return badBill
	}
	return nil
}
func validBills(hosts []saved, bills map[string]billRecord) bool {
	if len(bills) > 200 || len(bills) > len(hosts) {
		return false
	}
	for id, r := range bills {
		if !idPattern.MatchString(id) || !slices.ContainsFunc(hosts, func(h saved) bool { return h.ID == id }) {
			return false
		}
		// Unknown time zones from older installations remain editable, with
		// countdowns suspended. Invalid financial data must still fail closed.
		if !money.ZoneSyntax(r.Zone) {
			return false
		}
		r.Zone = "UTC"
		if r.validate() != nil {
			return false
		}
	}
	return true
}

// Decode exact, unique field names. Derived data, revision and reminder
// state never come from a client-supplied struct.
func decodeBill(raw string) (billRecord, error) {
	var r billRecord
	if len(raw) > 4096 || !utf8.ValidString(raw) {
		return r, badBill
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	if tok, e := dec.Token(); e != nil || tok != json.Delim('{') {
		return r, badBill
	}
	var amount string
	fields := map[string]*string{"Provider": &r.Provider, "Region": &r.Region, "Route": &r.Route, "Purchase": &r.Purchase, "Due": &r.Due, "Zone": &r.Zone, "Currency": &r.Currency, "Amount": &amount}
	for dec.More() {
		tok, e := dec.Token()
		key, ok := tok.(string)
		if e != nil || !ok {
			return r, badBill
		}
		if key == "Months" && r.Months == 0 {
			if dec.Decode(&r.Months) != nil || r.Months == 0 {
				return r, money.ErrPrice
			}
			continue
		}
		dest := fields[key]
		if dest == nil {
			return r, badBill
		}
		token, e := dec.Token()
		str, ok := token.(string)
		if e != nil || !ok {
			return r, badBill
		}
		*dest = str
		delete(fields, key)
	}
	if tok, e := dec.Token(); e != nil || tok != json.Delim('}') {
		return r, badBill
	}
	if _, e := dec.Token(); e != io.EOF {
		return r, badBill
	}
	if r.Months == 0 {
		r.Months = 1
	}
	if amount != "" {
		m, e := money.Minor(amount, r.Currency)
		if e != nil {
			return r, e
		}
		r.Minor = m
		r.Known = true
	}
	return r, r.validate()
}

// Higher stages subsume earlier reminders, including days missed while locked.
func billStage(days int) int {
	for i, n := range []int{-1, 0, 1, 3, 7, 30} {
		if days <= n {
			return 6 - i
		}
	}
	return 0
}

type BillView struct {
	ID, Provider, Region, Route, Purchase, Due, Zone, Currency, Amount, Next string
	Months, Days, Stage                                                      int
	Review, UnknownZone                                                      bool
}
type CurrencyTotal struct {
	Currency, Monthly, Annual, Due, Overdue string
	Count                                   int
}
type amounts struct {
	annual, due, overdue int64
	count                int
}

func (a *amounts) add(r billRecord, days int, month string) {
	a.count++
	a.annual += r.Minor * int64(12/r.Months)
	if days < 0 {
		a.overdue += r.Minor
	} else if strings.HasPrefix(r.Due, month+"-") {
		a.due += r.Minor
	}
}
func (a amounts) total(code string) CurrencyTotal {
	return CurrencyTotal{code, money.Text((a.annual+6)/12, code), money.Text(a.annual, code), money.Text(a.due, code), money.Text(a.overdue, code), a.count}
}
